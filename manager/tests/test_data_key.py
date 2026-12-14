"""REQ-293, REQ-294: the data key cipher and its start-up check (TASK-264, -265).

Checks CHK-M12-001 to CHK-M12-030 of tests/m12/test-plan.md. Replaces
test_vault.py. Expected values come from TS §8.6 "Data key" (owner decision
2026-12-14): AES-256-GCM, a stored value is `bitscan:v1:` + base64url(nonce
(96 bits) || ciphertext || tag), AAD `bitscan-manager:v1`, the key file holds 32
random bytes in base64 on its first line, start-up exits 2 naming the variable
when the file is missing or not exactly 32 base64 bytes, and any value that
cannot be decrypted (wrong key, damaged, or stored before the switch) fails
closed. The independent oracle is `cryptography`'s AESGCM, called directly.
"""

import base64
import gc
import logging
import secrets
from pathlib import Path

import pytest
from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from pydantic import SecretStr

from bitscan_manager.auth.data_key import (
    CipherUnavailable,
    DataKeyCipher,
    parse_data_key,
)
from bitscan_manager.cli.serve import serve_main
from bitscan_manager.config import (
    ConfigError,
    leftover_vault_vars,
    load_serve_config,
)
from bitscan_manager.runtime import TotpCipher

from .canary import new_canary, sweep
from .data_key_support import (
    OTHER_KEY_B64,
    TEST_KEY_B64,
    TEST_KEY_BYTES,
    make_cipher,
    new_key_b64,
    write_key_file,
)

PREFIX = "bitscan:v1:"
AAD = b"bitscan-manager:v1"
NONCE = 12
TAG = 16


def parts(value: str) -> tuple[bytes, bytes]:
    """(nonce, ciphertext || tag) of a stored value, decoded independently."""
    assert value.startswith(PREFIX)
    sealed = base64.urlsafe_b64decode(value[len(PREFIX) :])
    return sealed[:NONCE], sealed[NONCE:]


def build(nonce: bytes, body: bytes) -> str:
    return PREFIX + base64.urlsafe_b64encode(nonce + body).decode("ascii")


def key_forms(key: bytes) -> list[str]:
    b64 = base64.b64encode(key).decode()
    return [
        b64,
        b64.rstrip("="),
        base64.urlsafe_b64encode(key).decode(),
        key.hex(),
        key.hex().upper(),
        key.decode("latin-1"),
    ]


# ------------------------------------------------------------ CHK-M12-001


@pytest.mark.parametrize(
    "plain",
    [
        b"",
        b"x",
        secrets.token_bytes(20),  # a TOTP seed
        bytes(range(256)),
        b"\x00" * 64,
        ("kubeconfig: é世界\n" * 40).encode(),
        secrets.token_bytes(1024 * 1024),  # a large kubeconfig
    ],
    ids=["empty", "one-byte", "seed", "all-bytes", "zeros", "unicode", "1MiB"],
)
def test_round_trip(plain: bytes) -> None:
    c = make_cipher()
    stored = c.encrypt(plain)
    assert isinstance(stored, str)
    assert c.decrypt(stored) == plain


def test_a_second_cipher_with_the_same_key_reads_the_value() -> None:
    stored = make_cipher().encrypt(b"seed-seed-seed")
    assert make_cipher().decrypt(stored) == b"seed-seed-seed"


def test_cipher_implements_the_runtime_protocol() -> None:
    proto: TotpCipher = make_cipher()
    assert proto.decrypt(proto.encrypt(b"s" * 20)) == b"s" * 20


# ------------------------------------------------------------ CHK-M12-002


@pytest.mark.parametrize("size", [0, 1, 15, 16, 17, 20, 1000])
def test_stored_format_matches_the_spec(size: int) -> None:
    plain = secrets.token_bytes(size)
    stored = make_cipher().encrypt(plain)
    assert stored.startswith(PREFIX)
    body = stored[len(PREFIX) :]
    assert body.isascii() and "+" not in body and "/" not in body
    sealed = base64.urlsafe_b64decode(body)
    assert len(sealed) == NONCE + size + TAG
    # The spec's own construction, with the library called directly:
    nonce, rest = sealed[:NONCE], sealed[NONCE:]
    assert AESGCM(TEST_KEY_BYTES).decrypt(nonce, rest, AAD) == plain


def test_a_value_built_independently_from_the_spec_is_read() -> None:
    nonce = secrets.token_bytes(NONCE)
    plain = b"independent-oracle"
    sealed = AESGCM(TEST_KEY_BYTES).encrypt(nonce, plain, AAD)
    assert make_cipher().decrypt(build(nonce, sealed)) == plain


def test_known_answer_vector() -> None:
    """A frozen value from the spec's construction (key 00..1f, zero nonce)."""
    nonce = bytes(NONCE)
    sealed = AESGCM(TEST_KEY_BYTES).encrypt(nonce, b"123456", AAD)
    frozen = PREFIX + base64.urlsafe_b64encode(nonce + sealed).decode()
    assert make_cipher().decrypt(frozen) == b"123456"
    assert make_cipher().decrypt(frozen) == b"123456"  # decrypt is repeatable


def test_the_stored_value_holds_no_form_of_the_plaintext() -> None:
    c = make_cipher()
    for _ in range(40):
        seed = secrets.token_bytes(20)
        stored = c.encrypt(seed)
        for form in (
            seed.hex(),
            seed.hex().upper(),
            base64.b64encode(seed).decode(),
            base64.urlsafe_b64encode(seed).decode(),
            base64.urlsafe_b64encode(seed).decode().rstrip("="),
            base64.b32encode(seed).decode(),
        ):
            assert form not in stored
        assert seed.decode("latin-1") not in stored


# ------------------------------------------------------------ CHK-M12-003


def test_each_encryption_uses_a_fresh_nonce() -> None:
    c = make_cipher()
    values = [c.encrypt(b"same plaintext") for _ in range(300)]
    assert len(set(values)) == 300
    nonces = {parts(v)[0] for v in values}
    assert len(nonces) == 300


def test_nonce_is_random_not_a_counter() -> None:
    c = make_cipher()
    nonces = [parts(c.encrypt(b"x"))[0] for _ in range(50)]
    assert all(n != bytes(NONCE) for n in nonces)
    ints = sorted(int.from_bytes(n, "big") for n in nonces)
    steps = {b - a for a, b in zip(ints, ints[1:], strict=False)}
    assert steps != {1}


# ------------------------------------------------------------ CHK-M12-004

MISMATCH = "ciphertext does not match the data key"


def flip(value: str, position: int) -> str:
    nonce, body = parts(value)
    raw = bytearray(nonce + body)
    raw[position] ^= 0x01
    return PREFIX + base64.urlsafe_b64encode(bytes(raw)).decode()


def test_every_single_byte_flip_is_detected() -> None:
    c = make_cipher()
    stored = c.encrypt(b"0123456789abcdef0123")  # 12 + 20 + 16 = 48 bytes
    total = NONCE + 20 + TAG
    for position in range(total):
        with pytest.raises(CipherUnavailable) as info:
            c.decrypt(flip(stored, position))
        assert str(info.value) == MISMATCH, position


def test_truncated_value_is_detected() -> None:
    c = make_cipher()
    stored = c.encrypt(b"truncate me, please")
    nonce, body = parts(stored)
    for cut in (1, 2, 8, len(body) - TAG + 1):
        with pytest.raises(CipherUnavailable) as info:
            c.decrypt(build(nonce, body[:-cut]))
        assert str(info.value) in {MISMATCH, "malformed ciphertext"}, cut


def test_appended_data_is_detected() -> None:
    c = make_cipher()
    nonce, body = parts(c.encrypt(b"append"))
    with pytest.raises(CipherUnavailable) as info:
        c.decrypt(build(nonce, body + b"\x00"))
    assert str(info.value) == MISMATCH


def test_wrong_aad_is_refused() -> None:
    plain = b"aad matters"
    nonce = secrets.token_bytes(NONCE)
    for aad in (b"", b"bitscan-manager:v2", b"bitscan-manager", b"vault", b"x" * 18):
        sealed = AESGCM(TEST_KEY_BYTES).encrypt(nonce, plain, aad)
        with pytest.raises(CipherUnavailable) as info:
            make_cipher().decrypt(build(nonce, sealed))
        assert str(info.value) == MISMATCH
    # and a value we write is bound to the AAD: decrypting it with another fails
    nonce2, body = parts(make_cipher().encrypt(plain))
    with pytest.raises(InvalidTag):
        AESGCM(TEST_KEY_BYTES).decrypt(nonce2, body, b"other")


def test_wrong_key_is_refused() -> None:
    stored = make_cipher().encrypt(b"seed")
    with pytest.raises(CipherUnavailable) as info:
        make_cipher(OTHER_KEY_B64).decrypt(stored)
    assert str(info.value) == MISMATCH


def test_one_bit_different_key_is_refused() -> None:
    stored = make_cipher().encrypt(b"seed")
    near = bytearray(TEST_KEY_BYTES)
    near[31] ^= 0x01
    other = DataKeyCipher(SecretStr(base64.b64encode(bytes(near)).decode()))
    with pytest.raises(CipherUnavailable):
        other.decrypt(stored)


def test_swapped_nonce_is_refused() -> None:
    c = make_cipher()
    n1, b1 = parts(c.encrypt(b"same plaintext"))
    n2, b2 = parts(c.encrypt(b"same plaintext"))
    assert n1 != n2
    for swapped in (build(n2, b1), build(n1, b2)):
        with pytest.raises(CipherUnavailable) as info:
            c.decrypt(swapped)
        assert str(info.value) == MISMATCH


def test_a_value_cannot_be_moved_to_another_prefix_version() -> None:
    stored = make_cipher().encrypt(b"seed")
    moved = stored.replace("bitscan:v1:", "bitscan:v2:", 1)
    with pytest.raises(CipherUnavailable) as info:
        make_cipher().decrypt(moved)
    assert str(info.value) == "malformed ciphertext"


# ------------------------------------------------------------ CHK-M12-005


@pytest.mark.parametrize(
    "old",
    [
        "vault:v1:AAAA",
        "vault:v1:" + base64.b64encode(bytes(range(40))).decode(),
        "vault:v2:xyz",
        "vault:v",
        "vault:v1:",
    ],
)
def test_a_value_from_openbao_says_so(old: str) -> None:
    with pytest.raises(CipherUnavailable) as info:
        make_cipher().decrypt(old)
    text = str(info.value)
    assert "OpenBao" in text
    assert "reset this user's TOTP" in text and "replace the kubeconfig" in text
    assert info.value.__cause__ is None and info.value.__context__ is None


# ------------------------------------------------------------ CHK-M12-006

# Deterministic (fixed nonce), so the parametrize ids are the same in every
# pytest-xdist worker.
VALID = build(
    bytes(range(NONCE)),
    AESGCM(TEST_KEY_BYTES).encrypt(bytes(range(NONCE)), b"x" * 20, AAD),
)


@pytest.mark.parametrize(
    "bad",
    [
        "",
        "x",
        "enc:00",
        "plain text",
        "Vault:v1:AAAA",  # the prefix check is exact
        "bitscan:v2:" + VALID[len(PREFIX) :],
        "BITSCAN:V1:" + VALID[len(PREFIX) :],
        " " + VALID,
        "bitscan:v1",
        PREFIX,  # empty body
        PREFIX + "!!!!",
        PREFIX + "A",  # not a multiple of 4 / too short
        PREFIX + "AAAA",  # 3 bytes: shorter than nonce + tag
        PREFIX + base64.urlsafe_b64encode(bytes(NONCE + TAG - 1)).decode(),
        PREFIX + VALID[len(PREFIX) :].replace("-", "+").replace("_", "/") + "+/",
        PREFIX + "AAAA+AAAA" + "A" * 40,  # standard alphabet, not url-safe
        PREFIX + "AAAA/AAAA" + "A" * 40,
        PREFIX + "é" * 40,
        PREFIX + VALID[len(PREFIX) :] + "\n",
        PREFIX + VALID[len(PREFIX) :][:-2],  # padding cut
        PREFIX + "AAAA AAAA" + "A" * 40,
    ],
    ids=lambda s: f"{len(s)}-{s[:12]!r}",
)
def test_a_malformed_value_fails_closed_with_one_clear_message(bad: str) -> None:
    with pytest.raises(CipherUnavailable) as info:
        make_cipher().decrypt(bad)
    assert str(info.value) in {"malformed ciphertext", MISMATCH}
    assert info.value.__cause__ is None and info.value.__context__ is None
    if len(bad) < len(PREFIX) + NONCE + TAG or not bad.startswith(PREFIX):
        assert str(info.value) == "malformed ciphertext"


def test_a_body_shorter_than_nonce_plus_tag_is_malformed() -> None:
    for size in (0, 1, NONCE - 1, NONCE, NONCE + 1, NONCE + TAG - 1):
        with pytest.raises(CipherUnavailable) as info:
            make_cipher().decrypt(build(bytes(size), b""))
        assert str(info.value) == "malformed ciphertext", size


def test_the_standard_base64_alphabet_is_not_accepted() -> None:
    """The format is base64url: a value rewritten with '+' and '/' is refused,
    even though it is the same bytes (a deterministic nonce finds '-' and '_')."""
    for counter in range(2000):
        nonce = counter.to_bytes(NONCE, "big")
        sealed = AESGCM(TEST_KEY_BYTES).encrypt(nonce, b"alphabet", AAD)
        value = build(nonce, sealed)
        if "-" in value or "_" in value:
            assert make_cipher().decrypt(value) == b"alphabet"  # url-safe form works
            std = value.replace("-", "+").replace("_", "/")
            with pytest.raises(CipherUnavailable) as info:
                make_cipher().decrypt(std)
            assert str(info.value) == "malformed ciphertext"
            return
    raise AssertionError("no url-safe character found")


def test_exactly_the_minimum_length_is_a_tag_failure_not_malformed() -> None:
    """nonce + tag with an empty ciphertext parses; only the tag check fails."""
    short = build(bytes(NONCE), bytes(TAG))
    with pytest.raises(CipherUnavailable) as info:
        make_cipher().decrypt(short)
    assert str(info.value) == MISMATCH
    # the one that does decrypt is the empty plaintext
    assert make_cipher().decrypt(make_cipher().encrypt(b"")) == b""


# ------------------------------------------------------------ CHK-M12-007

GOOD_KEY = base64.b64encode(bytes(range(32))).decode()


def parse(text: str) -> bytes:
    return parse_data_key(SecretStr(text))


def test_parse_accepts_the_file_the_runbook_writes() -> None:
    assert parse(GOOD_KEY) == bytes(range(32))
    assert parse(GOOD_KEY + "\n") == bytes(range(32))
    assert parse(GOOD_KEY + "\r\n") == bytes(range(32))
    assert parse("\n" + GOOD_KEY + "\n\n") == bytes(range(32))


def test_parse_accepts_standard_alphabet_characters() -> None:
    key = bytes([0xFB, 0xFF] * 16)  # base64 has both '+' and '/'
    text = base64.b64encode(key).decode()
    assert "+" in text and "/" in text
    assert parse(text) == key


def test_parse_uses_the_first_line_only() -> None:
    other = base64.b64encode(bytes(range(100, 132))).decode()
    assert parse(GOOD_KEY + "\n" + other + "\n") == bytes(range(32))
    assert parse(GOOD_KEY + "\nnot a key at all\n") == bytes(range(32))
    assert parse(GOOD_KEY + "\n\n\n###\n") == bytes(range(32))


@pytest.mark.parametrize("size", [0, 1, 16, 24, 31, 33, 48, 64])
def test_parse_refuses_a_key_of_the_wrong_length(size: int) -> None:
    text = base64.b64encode(secrets.token_bytes(size)).decode()
    with pytest.raises(ConfigError) as info:
        parse(text)
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)
    assert sweep([text] if text else [], info.value) == []


@pytest.mark.parametrize(
    "text",
    [
        "",
        "   ",
        "\n",
        "\n\n",
        "!!!!" * 11,
        "not base64 at all",
        GOOD_KEY[:-1],  # padding missing and length off
        GOOD_KEY[:-4],
        GOOD_KEY + "A",  # trailing data on the line
        GOOD_KEY[:20] + " " + GOOD_KEY[20:],  # embedded space
        GOOD_KEY.replace("+", "-").replace("/", "_") + "A",
        "é" * 44,
        "A" * 43,  # 32 bytes unpadded would be 43 chars; 43 'A' is not valid
        GOOD_KEY.replace("A", "*", 1) if "A" in GOOD_KEY else GOOD_KEY[:-1] + "*",
        "0x" + bytes(range(32)).hex(),
        bytes(range(32)).hex(),  # 64 hex chars decode as 48 bytes of base64
    ],
    ids=lambda s: (s[:16] + "...") if len(s) > 16 else repr(s),
)
def test_parse_refuses_what_is_not_a_32_byte_base64_key(text: str) -> None:
    with pytest.raises(ConfigError) as info:
        parse(text)
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)
    assert info.value.__cause__ is None and info.value.__context__ is None


def test_data_key_cipher_refuses_a_bad_key_at_construction() -> None:
    for text in ("", "abc", GOOD_KEY[:-4], base64.b64encode(b"x" * 16).decode()):
        with pytest.raises(ConfigError):
            DataKeyCipher(SecretStr(text))


def test_parse_error_never_quotes_the_file() -> None:
    canary = new_canary("keytext")
    for text in (
        canary,
        canary + "\n" + GOOD_KEY,
        base64.b64encode(canary.encode()).decode(),
    ):
        with pytest.raises(ConfigError) as info:
            parse(text)
        assert (
            sweep([canary, base64.b64encode(canary.encode()).decode()], info.value)
            == []
        )
        assert info.value.__cause__ is None and info.value.__context__ is None


# ------------------------------------------------------------ CHK-M12-008


def test_nothing_secret_is_in_repr_str_errors_or_logs(
    caplog: pytest.LogCaptureFixture, capsys: pytest.CaptureFixture[str]
) -> None:
    caplog.set_level(logging.DEBUG)
    key = secrets.token_bytes(32)
    key_text = base64.b64encode(key).decode()
    c = DataKeyCipher(SecretStr(key_text))
    plain = new_canary("plain").encode()
    stored = c.encrypt(plain)
    assert c.decrypt(stored) == plain
    plain_forms = [plain.decode(), plain.hex(), base64.b64encode(plain).decode()]
    secret_forms = [*key_forms(key), *plain_forms]
    # object texts
    texts = [repr(c), str(c), repr([c]), repr({"c": c}), f"{c!r}", format(c, "")]
    texts += [repr(vars(c)), repr(getattr(c, "__dict__", {}))]
    assert sweep(secret_forms, *texts) == []
    # failures of every kind: no key, plaintext or ciphertext in them or their chain
    nonce, body = parts(stored)
    failures = [
        build(nonce, bytes(b ^ 1 for b in body)),  # tampered
        PREFIX + "!!!",  # malformed
        "vault:v1:" + stored[len(PREFIX) :],  # old prefix
        build(nonce, body[:-1]),
    ]
    for bad in failures:
        with pytest.raises(CipherUnavailable) as info:
            c.decrypt(bad)
        exc = info.value
        assert exc.__cause__ is None and exc.__context__ is None
        assert str(exc) == str(exc.args[0]) and len(exc.args) == 1
        body_text = bad[bad.index(":", bad.index(":") + 1) + 1 :]
        assert sweep([*secret_forms, bad, body_text], exc) == []
        assert body_text not in repr(exc)
    out = capsys.readouterr()
    assert sweep(secret_forms, caplog.text, out.out, out.err) == []
    del c
    gc.collect()


def test_repr_is_the_same_for_two_different_keys() -> None:
    assert repr(make_cipher()) == repr(make_cipher(OTHER_KEY_B64))
    assert TEST_KEY_B64 not in repr(make_cipher())


def test_config_error_for_the_key_has_no_chain_even_from_a_bad_base64() -> None:
    with pytest.raises(ConfigError) as info:
        parse("@@@@")
    assert info.value.__cause__ is None
    assert info.value.__context__ is None


# ------------------------------------------------------------ CHK-M12-010

SERVE_FILES = ("app_dsn", "retention_dsn", "tls_cert", "tls_key")


def serve_env(tmp: Path, key_text: str | None, **extra: str) -> dict[str, str]:
    dsn = "host=db.example port=5432 dbname=bitscan user=u password=pw sslmode=require"
    for name in SERVE_FILES:
        (tmp / name).write_text(dsn + "\n" if "dsn" in name else name + "\n")
    env = {
        "BITSCAN_DB_DSN_FILE": str(tmp / "app_dsn"),
        "BITSCAN_RETENTION_DSN_FILE": str(tmp / "retention_dsn"),
        "BITSCAN_TLS_CERT_FILE": str(tmp / "tls_cert"),
        "BITSCAN_TLS_KEY_FILE": str(tmp / "tls_key"),
        "BITSCAN_AUDIT_SINK": "https://sink.example/a",
    }
    if key_text is not None:
        (tmp / "data_key").write_text(key_text)
        env["BITSCAN_DATA_KEY_FILE"] = str(tmp / "data_key")
    env.update(extra)
    return env


def test_a_good_key_file_loads_into_the_serve_config(tmp_path: Path) -> None:
    cfg = load_serve_config(serve_env(tmp_path, GOOD_KEY + "\n"))
    assert isinstance(cfg.data_key, SecretStr)
    assert parse_data_key(cfg.data_key) == bytes(range(32))
    assert GOOD_KEY not in repr(cfg) and GOOD_KEY not in str(cfg)
    names = {f for f in vars(cfg)}
    assert not names & {"vault_addr", "totp_key_ref", "vault_token"}
    assert "data_key" in names


def test_a_missing_variable_names_it(tmp_path: Path) -> None:
    with pytest.raises(ConfigError) as info:
        load_serve_config(serve_env(tmp_path, None))
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)


def test_a_missing_file_names_the_variable(tmp_path: Path) -> None:
    env = serve_env(tmp_path, None, BITSCAN_DATA_KEY_FILE=str(tmp_path / "nope"))
    with pytest.raises(ConfigError) as info:
        load_serve_config(env)
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)


@pytest.mark.parametrize(
    "content",
    [
        "",
        "\n",
        "   \n",
        "short\n",
        GOOD_KEY[:-4] + "\n",
        base64.b64encode(b"x" * 16).decode() + "\n",
        base64.b64encode(b"x" * 33).decode() + "\n",
        "!" * 44 + "\n",
    ],
)
def test_an_invalid_key_file_is_refused_naming_the_variable(
    tmp_path: Path, content: str
) -> None:
    with pytest.raises(ConfigError) as info:
        load_serve_config(serve_env(tmp_path, content))
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)
    assert content.strip() == "" or content.strip() not in str(info.value)


def test_a_directory_is_not_a_key_file(tmp_path: Path) -> None:
    (tmp_path / "keydir").mkdir()
    env = serve_env(tmp_path, None, BITSCAN_DATA_KEY_FILE=str(tmp_path / "keydir"))
    with pytest.raises(ConfigError) as info:
        load_serve_config(env)
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)


def test_a_plain_lookalike_variable_is_not_read(tmp_path: Path) -> None:
    env = serve_env(tmp_path, None, BITSCAN_DATA_KEY=GOOD_KEY)
    with pytest.raises(ConfigError) as info:
        load_serve_config(env)
    assert "BITSCAN_DATA_KEY_FILE" in str(info.value)


# ------------------------------------------------------------ CHK-M12-011

LEFTOVER = ("BITSCAN_VAULT_ADDR", "BITSCAN_TOTP_KEY_REF", "BITSCAN_VAULT_TOKEN_FILE")


def test_leftover_vault_variables_are_ignored_by_the_loader(tmp_path: Path) -> None:
    secret = new_canary("leftover")
    env = serve_env(
        tmp_path,
        GOOD_KEY + "\n",
        BITSCAN_VAULT_ADDR="https://" + secret,
        BITSCAN_TOTP_KEY_REF=secret,
        BITSCAN_VAULT_TOKEN_FILE=str(tmp_path / "missing-token-file"),
    )
    cfg = load_serve_config(env)
    assert sweep([secret], repr(cfg), str(cfg)) == []


def test_leftover_helper_returns_names_in_order_and_never_values() -> None:
    env = {
        "BITSCAN_VAULT_TOKEN_FILE": "/very/secret/path",
        "BITSCAN_VAULT_ADDR": "https://x",
        "OTHER": "1",
    }
    assert leftover_vault_vars(env) == [
        "BITSCAN_VAULT_ADDR",
        "BITSCAN_VAULT_TOKEN_FILE",
    ]
    assert leftover_vault_vars({}) == []
    assert leftover_vault_vars({"BITSCAN_DATA_KEY_FILE": "x"}) == []


def test_serve_with_a_bad_key_exits_2_naming_the_variable(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    key_canary = new_canary("badkey")
    env = serve_env(tmp_path, key_canary + "\n")
    code = serve_main(env, queue_dir=tmp_path / "q")
    err = capsys.readouterr().err
    assert code == 2
    assert "BITSCAN_DATA_KEY_FILE" in err
    assert key_canary not in err
    assert not (tmp_path / "q").exists()  # nothing started


def test_serve_with_no_key_exits_2_naming_the_variable(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    code = serve_main(serve_env(tmp_path, None), queue_dir=tmp_path / "q")
    assert code == 2
    assert "BITSCAN_DATA_KEY_FILE" in capsys.readouterr().err


def test_serve_warns_once_naming_leftover_variables_only(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    token_path = f"/run/credentials/{new_canary('tokpath')}"
    addr = "https://" + new_canary("addr")
    ref = new_canary("ref")
    env = serve_env(
        tmp_path,
        None,  # start-up fails too: an operator who forgot the new variable sees both
        BITSCAN_VAULT_ADDR=addr,
        BITSCAN_TOTP_KEY_REF=ref,
        BITSCAN_VAULT_TOKEN_FILE=token_path,
    )
    code = serve_main(env, queue_dir=tmp_path / "q")
    err = capsys.readouterr().err
    assert code == 2
    warnings = [ln for ln in err.splitlines() if "ignoring" in ln]
    assert len(warnings) == 1
    for name in LEFTOVER:
        assert name in warnings[0]
    assert "BITSCAN_DATA_KEY_FILE" in err
    for value in (addr, ref, token_path):
        assert value not in err


@pytest.mark.parametrize("name", LEFTOVER)
def test_serve_warning_names_only_the_variable_that_is_set(
    tmp_path: Path, capsys: pytest.CaptureFixture[str], name: str
) -> None:
    env = serve_env(tmp_path, None, **{name: "value-" + secrets.token_hex(4)})
    serve_main(env, queue_dir=tmp_path / "q")
    err = capsys.readouterr().err
    warnings = [ln for ln in err.splitlines() if "ignoring" in ln]
    assert len(warnings) == 1 and name in warnings[0]
    for other in LEFTOVER:
        if other != name:
            assert other not in warnings[0]


def test_no_warning_without_leftover_variables(
    tmp_path: Path, capsys: pytest.CaptureFixture[str]
) -> None:
    serve_main(serve_env(tmp_path, "bad\n"), queue_dir=tmp_path / "q")
    assert "ignoring" not in capsys.readouterr().err


def test_a_key_file_helper_writes_a_loadable_file(tmp_path: Path) -> None:
    path = write_key_file(tmp_path / "k", new_key_b64())
    assert len(parse_data_key(SecretStr(Path(path).read_text()))) == 32
