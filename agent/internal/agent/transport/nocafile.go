package transport

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"errors"
)

// NewNoCAConfig builds the client TLS configuration for an agent without
// ca_file (owner decision 2026-12-27). TLS only encrypts the connection:
// any manager certificate is accepted, and neither it nor its key is ever
// stored, so the manager may change its certificate at any time. Whoever can
// intercept the connection can therefore pose as the manager.
//
// Only when pinHex (manager_spki_sha256) is set must the SHA-256 of the
// manager's leaf key match it, on every handshake, before any request byte is
// sent.
func NewNoCAConfig(pinHex string) (*tls.Config, error) {
	cfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
	}
	if pinHex == "" {
		return cfg, nil
	}
	pin, err := hex.DecodeString(pinHex)
	if err != nil || len(pin) != sha256.Size {
		return nil, errors.New("transport: manager_spki_sha256 must be 64 hex characters")
	}
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return ErrPinMismatch
		}
		sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
		if subtle.ConstantTimeCompare(sum[:], pin) != 1 {
			return ErrPinMismatch
		}
		return nil
	}
	return cfg, nil
}
