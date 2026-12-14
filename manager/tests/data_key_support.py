"""Data key fixtures (TS §8.6 "Data key"; REQ-293, REQ-294; tester-owned).

Replaces the old fake OpenBao Transit server. Tests build a real
`DataKeyCipher` from a fixed test key, write key files for `serve`, and use a
switchable wrapper to simulate a cipher failure (or a wrong key) without a
network.
"""

import base64
import secrets
from pathlib import Path

from pydantic import SecretStr

from bitscan_manager.auth.data_key import CipherUnavailable, DataKeyCipher

# A fixed, obviously-test key: bytes 0x00..0x1f. Never a real secret.
TEST_KEY_BYTES = bytes(range(32))
TEST_KEY_B64 = base64.b64encode(TEST_KEY_BYTES).decode("ascii")
OTHER_KEY_B64 = base64.b64encode(bytes(range(32, 64))).decode("ascii")


def new_key_b64() -> str:
    """A fresh random 32-byte key in the file format (base64, one line)."""
    return base64.b64encode(secrets.token_bytes(32)).decode("ascii")


def make_cipher(key_b64: str = TEST_KEY_B64) -> DataKeyCipher:
    return DataKeyCipher(SecretStr(key_b64))


def write_key_file(path: Path, key_b64: str | None = None) -> str:
    """Write a key file (key + newline, like `base64` output); returns its path."""
    path.write_text((key_b64 or TEST_KEY_B64) + "\n", encoding="utf-8")
    return str(path)


class SwitchableCipher:
    """A real DataKeyCipher that a test can switch into failure.

    `down = True` makes both calls raise CipherUnavailable, as an undecryptable
    value (wrong key, damaged or pre-switch value) or a failed encrypt would.
    `encrypted` records every plaintext handed to encrypt().
    `use_wrong_key()` swaps in another key: values stored before can no longer
    be decrypted (the real "wrong key" failure), new values use the new key.
    """

    def __init__(self, key_b64: str = TEST_KEY_B64) -> None:
        self.down = False
        self.encrypted: list[bytes] = []
        self._inner = make_cipher(key_b64)

    def use_wrong_key(self) -> None:
        self._inner = make_cipher(OTHER_KEY_B64)

    def encrypt(self, seed: bytes) -> str:
        if self.down:
            raise CipherUnavailable("ciphertext does not match the data key")
        self.encrypted.append(seed)
        return self._inner.encrypt(seed)

    def decrypt(self, ciphertext: str) -> bytes:
        if self.down:
            raise CipherUnavailable("ciphertext does not match the data key")
        return self._inner.decrypt(ciphertext)
