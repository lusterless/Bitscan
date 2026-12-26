package transport

import (
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/url"
	"strings"
	"sync"
)

// ErrManagerKeyChanged is returned by the handshake when the manager's leaf
// key is not the one this agent recorded on first use.
var ErrManagerKeyChanged = errors.New("transport: the manager's key is not the one recorded at enrolment; if the change is intended, set manager_spki_sha256 to the new key")

// ErrManagerUntrusted is returned when an agent that is not enrolling has no
// recorded key and the manager's certificate does not verify.
var ErrManagerUntrusted = errors.New("transport: the manager's certificate does not verify and no key was recorded at enrolment")

// KeyStore keeps the manager key recorded on first use, with the host:port it
// was met at. ManagerKey returns an error matching fs.ErrNotExist when none is
// recorded.
type KeyStore interface {
	ManagerKey() (spkiSHA256, address string, err error)
	SaveManagerKey(spkiSHA256, address string) error
}

// HostState is what the state directory holds at start-up.
type HostState struct {
	Enrolling bool // enroll.token exists
	Enrolled  bool // an agent token exists, so the host has enrolled before
}

// NewFirstUseConfig builds the client TLS configuration for an agent without
// ca_file (TS §3.2 Transport, owner decision 2026-12-26). The manager's leaf
// key is checked on every handshake, before any request byte is sent:
//
//  1. pinHex (manager_spki_sha256), when set, must match, and decides alone;
//  2. otherwise a recorded key must match, and decides alone;
//  3. otherwise a certificate that verifies against the system store for the
//     URL's host is accepted, and nothing is recorded;
//  4. otherwise, only while enrolling, the key is recorded and accepted.
//
// Once this process has met a manager by rule 2, 3 or 4, rule 4 no longer
// applies. A host that has never enrolled ignores a key recorded at another
// address, so a wrong manager address at install can be corrected.
func NewFirstUseConfig(managerURL, pinHex string, keys KeyStore, host HostState, log *slog.Logger) (*tls.Config, error) {
	u, err := url.Parse(managerURL)
	if err != nil || u.Hostname() == "" {
		return nil, errors.New("transport: manager_url must be an https:// URL")
	}
	name, address := u.Hostname(), strings.ToLower(u.Host)
	if u.Port() == "" {
		address += ":443"
	}
	var pin []byte
	if pinHex != "" {
		if pin, err = decodeKeyHash(pinHex); err != nil {
			return nil, errors.New("transport: manager_spki_sha256 must be 64 hex characters")
		}
	}
	var mu sync.Mutex
	mayLearn := host.Enrolling
	mayForget := host.Enrolling && !host.Enrolled
	verify := func(cs tls.ConnectionState) error {
		if len(cs.PeerCertificates) == 0 {
			return ErrManagerUntrusted
		}
		sum := sha256.Sum256(cs.PeerCertificates[0].RawSubjectPublicKeyInfo)
		if pin != nil {
			if subtle.ConstantTimeCompare(sum[:], pin) != 1 {
				return ErrPinMismatch
			}
			return nil
		}
		mu.Lock()
		defer mu.Unlock()
		saved, savedAt, err := keys.ManagerKey()
		switch {
		case err == nil && mayForget && savedAt != address:
			// recorded at a mistaken address, before the host ever enrolled
		case err == nil:
			mayLearn = false
			want, err := decodeKeyHash(saved)
			if err != nil {
				return errors.New("transport: the recorded manager key is unreadable")
			}
			if subtle.ConstantTimeCompare(sum[:], want) != 1 {
				return ErrManagerKeyChanged
			}
			return nil
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("transport: %w", err)
		}
		if verifySystem(cs, name) == nil {
			mayLearn, mayForget = false, false
			return nil
		}
		if !mayLearn {
			return ErrManagerUntrusted
		}
		key := hex.EncodeToString(sum[:])
		if err := keys.SaveManagerKey(key, address); err != nil {
			return fmt.Errorf("transport: %w", err)
		}
		mayLearn, mayForget = false, false
		log.Info("first connection: the manager's key is recorded and no other key is accepted from now on", "manager_spki_sha256", key)
		return nil
	}
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		// Go's own check would refuse a self-signed manager. VerifyConnection
		// replaces it, on full and resumed handshakes alike.
		InsecureSkipVerify: true, //nolint:gosec // G402: VerifyConnection checks the manager's key (TS §3.2)
		VerifyConnection: func(cs tls.ConnectionState) error {
			err := verify(cs)
			if err != nil {
				log.Error("the manager was refused; nothing was sent to it", "reason", err.Error())
			}
			return err
		},
	}, nil
}

func decodeKeyHash(s string) ([]byte, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != sha256.Size {
		return nil, errors.New("not 64 hex characters")
	}
	return b, nil
}

// verifySystem makes Go's normal chain and host-name checks against the
// system store. host is the URL's host, because an IP address is not sent as
// a server name and so is missing from the connection state.
func verifySystem(cs tls.ConnectionState, host string) error {
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{DNSName: host, Intermediates: inter})
	return err
}
