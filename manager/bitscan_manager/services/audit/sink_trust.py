"""How the manager trusts the audit sink (TS §5.3; owner decision 2026-12-26).

No CA is needed. On the first connection to a sink the manager checks its
certificate against the system CA store. If that succeeds, the sink must keep
verifying. If not, the manager records the sink's public key and accepts no
other key from then on. The choice is kept in one file, for one host and port;
emptying the file, or changing BITSCAN_AUDIT_SINK, starts over. If the file is
missing but the sink has acknowledged entries before (an upgrade from 0.7.0 or
earlier, or a lost file), the sink must verify. Nothing is sent before the check
has passed.
"""

import hashlib
import hmac
import logging
import os
import socket
import ssl
from pathlib import Path
from typing import Any, Final, Self

from cryptography import x509
from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat

TRUST_FILE: Final = "sink-trust"
_ACKED: Final = "acked.json"  # written by DiskQueue in the same folder
_PUBLIC: Final = "system-ca"
_HEX: Final = frozenset("0123456789abcdef")

log = logging.getLogger(__name__)


class SinkTrustError(ssl.SSLError):
    """The sink is not the one that was trusted first."""


def spki_sha256(der: bytes) -> str:
    key = x509.load_der_x509_certificate(der).public_key()
    spki = key.public_bytes(Encoding.DER, PublicFormat.SubjectPublicKeyInfo)
    return hashlib.sha256(spki).hexdigest()


class SinkTlsContext(ssl.SSLContext):
    """A client context whose wrap_socket returns only a trusted sink. It does
    not verify by itself, so only wrap_socket may be used."""

    _file: Path
    _sink: str
    _verified: ssl.SSLContext

    def __new__(cls, *_args: Any, **_kwargs: Any) -> Self:
        return super().__new__(cls, ssl.PROTOCOL_TLS_CLIENT)

    def __init__(self, file: Path, host: str, port: int) -> None:
        self.check_hostname = False
        self.verify_mode = ssl.CERT_NONE
        self.minimum_version = ssl.TLSVersion.TLSv1_2
        self._file, self._sink = file, f"{host.lower()}:{port}"
        self._verified = ssl.create_default_context()
        self._verified.minimum_version = ssl.TLSVersion.TLSv1_2

    def wrap_bio(self, *_args: Any, **_kwargs: Any) -> ssl.SSLObject:
        raise NotImplementedError("the sink check needs wrap_socket")

    def wrap_socket(
        self,
        sock: socket.socket,
        server_side: bool = False,
        do_handshake_on_connect: bool = True,
        suppress_ragged_eofs: bool = True,
        server_hostname: str | bytes | None = None,
        session: ssl.SSLSession | None = None,
    ) -> ssl.SSLSocket:
        trusted = self._load()
        if trusted is None or trusted == _PUBLIC:
            peer, timeout = sock.getpeername(), sock.gettimeout()
            try:
                tls = self._verified.wrap_socket(sock, server_hostname=server_hostname)
            except ssl.SSLCertVerificationError:
                if trusted == _PUBLIC:
                    self._refused("its certificate no longer verifies")
                    raise
            else:
                if trusted is None:
                    self._save_or_close(tls, _PUBLIC)
                return tls
            # The failed handshake used up the connection.
            sock = socket.create_connection(peer[:2], timeout)
        try:
            tls = super().wrap_socket(sock, server_hostname=server_hostname)
        except BaseException:
            sock.close()
            raise
        key = spki_sha256(tls.getpeercert(binary_form=True) or b"")
        if trusted is None:
            self._save_or_close(tls, key)
            log.warning(
                "first connection to the audit sink: its key is recorded and no "
                "other key is accepted from now on; key sha256 %s",
                key,
            )
        elif not hmac.compare_digest(key, trusted):
            tls.close()
            self._refused("its key is not the recorded one")
            raise SinkTrustError("the audit sink's key is not the recorded one")
        return tls

    def _refused(self, why: str) -> None:
        log.error(
            "audit sink refused, nothing was sent: %s; if the change is "
            "intended, empty %s and restart",
            why,
            self._file,
        )

    def _load(self) -> str | None:
        try:
            text = self._file.read_text(encoding="utf-8")
        except FileNotFoundError:
            return _PUBLIC if self._file.with_name(_ACKED).exists() else None
        except UnicodeDecodeError:
            text = "?"
        if not text.strip():
            return None
        sink, _, value = text.removesuffix("\n").partition(" ")
        if not sink or not (
            value == _PUBLIC or (len(value) == 64 and _HEX.issuperset(value))
        ):
            self._refused("the trust file is unreadable")
            raise SinkTrustError("the audit sink trust file is unreadable")
        return value if sink == self._sink else None

    def _save_or_close(self, tls: ssl.SSLSocket, value: str) -> None:
        """An identity that cannot be recorded is not trusted."""
        try:
            tmp = self._file.with_name(f".{self._file.name}.tmp")
            tmp.unlink(missing_ok=True)
            fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
            with os.fdopen(fd, "w", encoding="utf-8") as out:
                out.write(f"{self._sink} {value}\n")
                out.flush()
                os.fsync(out.fileno())
            tmp.replace(self._file)
            folder = os.open(self._file.parent, os.O_RDONLY)
            try:
                os.fsync(folder)
            finally:
                os.close(folder)
        except BaseException:
            tls.close()
            raise
