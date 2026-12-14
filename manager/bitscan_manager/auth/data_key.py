"""Data key cipher for TOTP seeds and kubeconfigs (TS §8.6 "Data key"; REQ-293).

AES-256-GCM with the key from BITSCAN_DATA_KEY_FILE. A stored value is
``bitscan:v1:`` + base64url(nonce(12 random bytes) || ciphertext || tag) with the
additional authenticated data ``bitscan-manager:v1``. Any failure raises
CipherUnavailable, which the app answers with 503 and changes nothing (#58); its
message names the cause only, never the key, a plaintext or a ciphertext.
"""

import base64
import binascii
import os
from typing import Final

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from pydantic import SecretStr

from bitscan_manager.config.startup import ConfigError

PREFIX: Final = "bitscan:v1:"
_OLD_PREFIX: Final = "vault:v"  # OpenBao Transit values from before the switch
_AAD: Final = b"bitscan-manager:v1"
_KEY_BYTES: Final = 32
_NONCE_BYTES: Final = 12
_TAG_BYTES: Final = 16


class CipherUnavailable(Exception):
    """A value could not be encrypted or decrypted; names the cause only."""


def parse_data_key(value: SecretStr) -> bytes:
    """The key from the file's first line: strict base64 of exactly 32 bytes."""
    lines = value.get_secret_value().strip().splitlines()
    key: bytes | None = None
    try:
        key = base64.b64decode(lines[0].strip(), validate=True) if lines else None
    except (binascii.Error, ValueError):
        pass
    if key is None or len(key) != _KEY_BYTES:
        raise ConfigError("BITSCAN_DATA_KEY_FILE must hold a base64 32-byte key")
    return key


class DataKeyCipher:
    """TotpCipher (runtime.py) backed by a local AES-256-GCM key."""

    def __init__(self, key: SecretStr) -> None:
        self._aead = AESGCM(parse_data_key(key))

    def __repr__(self) -> str:
        return "DataKeyCipher()"

    def encrypt(self, seed: bytes) -> str:
        nonce = os.urandom(_NONCE_BYTES)
        # AESGCM returns ciphertext || tag; the nonce goes in front.
        sealed = nonce + self._aead.encrypt(nonce, seed, _AAD)
        return PREFIX + base64.urlsafe_b64encode(sealed).decode("ascii")

    def decrypt(self, ciphertext: str) -> bytes:
        failure: str | None = None
        plaintext = b""
        if ciphertext.startswith(_OLD_PREFIX):
            failure = (
                "stored with OpenBao before the switch; reset this user's TOTP "
                "or replace the kubeconfig"
            )
        else:
            sealed = _unseal(ciphertext)
            if sealed is None:
                failure = "malformed ciphertext"
            else:
                try:
                    plaintext = self._aead.decrypt(
                        sealed[:_NONCE_BYTES], sealed[_NONCE_BYTES:], _AAD
                    )
                except InvalidTag:
                    failure = "ciphertext does not match the data key"
        # Raised outside the except blocks, so nothing is chained.
        if failure is not None:
            raise CipherUnavailable(failure)
        return plaintext


def _unseal(ciphertext: str) -> bytes | None:
    """nonce || ciphertext || tag, or None if the value is not well formed."""
    if not ciphertext.startswith(PREFIX):
        return None
    body = ciphertext[len(PREFIX) :]
    if "+" in body or "/" in body or not body.isascii():
        return None
    sealed: bytes | None = None
    try:
        sealed = base64.b64decode(
            body.replace("-", "+").replace("_", "/"), validate=True
        )
    except (binascii.Error, ValueError):
        pass
    if sealed is None or len(sealed) < _NONCE_BYTES + _TAG_BYTES:
        return None
    return sealed
