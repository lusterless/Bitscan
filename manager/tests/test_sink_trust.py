"""The audit sink needs no CA (TS §5.3; owner decision 2026-12-26): its key is
recorded on the first connection and no other key is accepted afterwards."""

import datetime as dt
import ipaddress
import socket
import ssl
import threading
from collections.abc import Callable, Iterator
from pathlib import Path

import pytest
from cryptography import x509
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.serialization import (
    Encoding,
    NoEncryption,
    PrivateFormat,
)
from cryptography.x509.oid import NameOID

from bitscan_manager.services.audit.sink_transport import (
    DeliveryError,
    SinkRecord,
    transport_from_url,
)
from bitscan_manager.services.audit.sink_trust import TRUST_FILE, spki_sha256

RECORD = SinkRecord(1, "alice", "auth.login", None, None, "2026-12-26", "00", "11")


class Sink:
    """An HTTPS or raw TLS server on one port that keeps what it receives."""

    def __init__(self, scheme: str, pem: Path, port: int = 0) -> None:
        self.received: list[bytes] = []
        self._context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        self._context.load_cert_chain(pem)
        self._scheme = scheme
        self._listener = socket.create_server(("127.0.0.1", port))
        self.port: int = self._listener.getsockname()[1]
        prefix = "https" if scheme == "https" else "syslog+tls"
        self.url = f"{prefix}://127.0.0.1:{self.port}"
        threading.Thread(target=self._serve, daemon=True).start()

    def _serve(self) -> None:
        while True:
            try:
                raw, _ = self._listener.accept()
            except OSError:
                return
            raw.settimeout(5)
            try:
                with self._context.wrap_socket(raw, server_side=True) as conn:
                    data = b""
                    while b"row_hash" not in data and (part := conn.recv(65536)):
                        data += part
                    if self._scheme == "https" and data:
                        conn.sendall(
                            b"HTTP/1.1 204 No Content\r\nConnection: close\r\n\r\n"
                        )
                    if data:
                        self.received.append(data)
            except OSError:
                raw.close()

    def close(self) -> None:
        # shutdown wakes the thread blocked in accept; close alone does not.
        self._listener.shutdown(socket.SHUT_RDWR)
        self._listener.close()


@pytest.fixture
def make_pem(tmp_path: Path) -> Callable[[str], Path]:
    def make(name: str) -> Path:
        key = ec.generate_private_key(ec.SECP256R1())
        subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, name)])
        now = dt.datetime.now(dt.UTC)
        cert = (
            x509.CertificateBuilder()
            .subject_name(subject)
            .issuer_name(subject)
            .public_key(key.public_key())
            .serial_number(x509.random_serial_number())
            .not_valid_before(now - dt.timedelta(hours=1))
            .not_valid_after(now + dt.timedelta(days=1))
            .add_extension(
                x509.SubjectAlternativeName(
                    [x509.IPAddress(ipaddress.ip_address("127.0.0.1"))]
                ),
                critical=False,
            )
            .sign(key, hashes.SHA256())
        )
        path = tmp_path / f"{name}.pem"
        path.write_bytes(
            key.private_bytes(Encoding.PEM, PrivateFormat.PKCS8, NoEncryption())
            + cert.public_bytes(Encoding.PEM)
        )
        return path

    return make


@pytest.fixture
def sinks() -> Iterator[Callable[..., Sink]]:
    started: list[Sink] = []

    def start(scheme: str, pem: Path, port: int = 0) -> Sink:
        started.append(Sink(scheme, pem, port))
        return started[-1]

    yield start
    for sink in started:
        try:
            sink.close()
        except OSError:
            pass


def key_of(pem: Path) -> str:
    cert = x509.load_pem_x509_certificate(pem.read_bytes().split(b"KEY-----\n")[-1])
    return spki_sha256(cert.public_bytes(Encoding.DER))


def send(url: str, trust_file: Path) -> None:
    transport = transport_from_url(url, trust_file=trust_file)
    try:
        transport.send([RECORD])
    finally:
        transport.close()


@pytest.mark.parametrize("scheme", ["https", "syslog"])
def test_first_key_is_recorded_and_another_is_refused(
    scheme: str,
    tmp_path: Path,
    make_pem: Callable[[str], Path],
    sinks: Callable[..., Sink],
    caplog: pytest.LogCaptureFixture,
) -> None:
    trust = tmp_path / TRUST_FILE
    one, two = make_pem("one"), make_pem("two")
    sink = sinks(scheme, one)
    send(sink.url, trust)
    assert trust.read_text() == f"127.0.0.1:{sink.port} {key_of(one)}\n"
    assert trust.stat().st_mode & 0o777 == 0o600
    send(sink.url, trust)  # the same key again
    sink.close()

    impostor = sinks(scheme, two, sink.port)
    with pytest.raises(DeliveryError) as failed:
        send(impostor.url, trust)
    assert failed.value.delivered == 0
    assert impostor.received == []
    assert key_of(one) in trust.read_text()
    assert "its key is not the recorded one" in caplog.text


def test_publicly_trusted_sink_must_stay_trusted(
    tmp_path: Path,
    make_pem: Callable[[str], Path],
    sinks: Callable[..., Sink],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    trust = tmp_path / TRUST_FILE
    public, own = make_pem("public"), make_pem("own")
    sink = sinks("https", public)
    monkeypatch.setenv("SSL_CERT_FILE", str(public))  # the "system store"
    send(sink.url, trust)
    assert trust.read_text() == f"127.0.0.1:{sink.port} system-ca\n"
    sink.close()

    impostor = sinks("https", own, sink.port)
    with pytest.raises(DeliveryError):
        send(impostor.url, trust)
    assert impostor.received == []
    assert trust.read_text().endswith(" system-ca\n")


def test_an_upgraded_manager_keeps_requiring_a_verified_sink(
    tmp_path: Path, make_pem: Callable[[str], Path], sinks: Callable[..., Sink]
) -> None:
    """0.7.0 shipped only to sinks that verified, and wrote no trust file."""
    (tmp_path / "acked.json").write_text("7")
    trust = tmp_path / TRUST_FILE
    sink = sinks("https", make_pem("one"))
    with pytest.raises(DeliveryError):
        send(sink.url, trust)
    assert sink.received == [] and not trust.exists()
    trust.write_text("")  # the documented way to trust another sink
    send(sink.url, trust)
    assert len(sink.received) == 1 and trust.read_text()


def test_non_ascii_sink_name(
    tmp_path: Path,
    make_pem: Callable[[str], Path],
    sinks: Callable[..., Sink],
    monkeypatch: pytest.MonkeyPatch,
) -> None:
    sink = sinks("syslog", make_pem("one"))
    real = socket.getaddrinfo
    monkeypatch.setattr(
        socket, "getaddrinfo", lambda _host, *a, **k: real("127.0.0.1", *a, **k)
    )
    trust = tmp_path / TRUST_FILE
    for _ in range(2):
        send(f"syslog+tls://b\u00fccher.example:{sink.port}", trust)
    assert trust.read_text(encoding="utf-8").startswith("b\u00fccher.example:")


def test_another_sink_address_starts_over(
    tmp_path: Path, make_pem: Callable[[str], Path], sinks: Callable[..., Sink]
) -> None:
    trust = tmp_path / TRUST_FILE
    trust.write_text(f"old.example:6514 {'0' * 64}\n")
    pem = make_pem("new")
    sink = sinks("https", pem)
    send(sink.url, trust)
    assert key_of(pem) in trust.read_text()


@pytest.mark.parametrize("content", ["junk", "127.0.0.1:1 xyz\n", "\xff"])
def test_unreadable_trust_file_is_refused(
    content: str,
    tmp_path: Path,
    make_pem: Callable[[str], Path],
    sinks: Callable[..., Sink],
) -> None:
    trust = tmp_path / TRUST_FILE
    trust.write_text(content, encoding="latin-1")
    sink = sinks("https", make_pem("one"))
    with pytest.raises(DeliveryError):
        send(sink.url, trust)
    assert sink.received == []


def test_a_key_that_cannot_be_recorded_is_not_trusted(
    tmp_path: Path, make_pem: Callable[[str], Path], sinks: Callable[..., Sink]
) -> None:
    sink = sinks("https", make_pem("one"))
    with pytest.raises((DeliveryError, OSError)):
        send(sink.url, tmp_path / "missing" / TRUST_FILE)
    assert sink.received == []
