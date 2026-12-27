// Tests for connecting without ca_file (owner decision 2026-12-27): any
// manager certificate is accepted and nothing is recorded; only a configured
// pin restricts the manager's key.
package transport_test

import (
	"crypto/tls"
	"errors"
	"strings"
	"testing"

	"bitscan.local/agent/internal/agent/transport"
)

func noCA(t *testing.T, pin string) *tls.Config {
	t.Helper()
	cfg, err := transport.NewNoCAConfig(pin)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestNoCAFile(t *testing.T) {
	p := newPKI(t)
	public := newLeaf(t, sysCA, local())
	cases := []struct {
		name    string
		srv     leaf
		pin     string
		refused bool
	}{
		{name: "unknown CA", srv: p.fromB},
		{name: "certificate for another name", srv: p.wrongHost},
		{name: "expired certificate", srv: p.expired},
		{name: "public certificate", srv: public},
		{name: "pin matches, either case", srv: p.fromB, pin: strings.ToUpper(pinOf(p.fromB.cert))},
		{name: "pin mismatch", srv: p.good, pin: pinOf(p.fromB.cert), refused: true},
		{name: "pin mismatch with a public certificate", srv: public, pin: pinOf(p.fromB.cert), refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.srv, 0, 0, tls.NoClientCert)
			_, err := post(noCA(t, tc.pin), s.URL)
			if !tc.refused {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if !errors.Is(err, transport.ErrPinMismatch) || !transport.IsVerifyError(err) {
				t.Fatalf("err = %v, want ErrPinMismatch", err)
			}
			if s.calls.Load() != 0 || s.bodyBytes.Load() != 0 {
				t.Fatalf("handler reached: %d calls, %d body bytes", s.calls.Load(), s.bodyBytes.Load())
			}
		})
	}
}

// The manager moves from a self-signed certificate to a public one (such as
// ACM) and back while the agent runs: every one is accepted.
func TestNoCAFileCertificateChanges(t *testing.T) {
	p := newPKI(t)
	cfg := noCA(t, "")
	for _, l := range []leaf{p.fromB, newLeaf(t, sysCA, local()), p.good, p.fromB} {
		s := newServer(t, l, 0, 0, tls.NoClientCert)
		if _, err := post(cfg, s.URL); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNoCAFileRefusesOldTLS(t *testing.T) {
	p := newPKI(t)
	s := newServer(t, p.fromB, tls.VersionTLS10, tls.VersionTLS11, tls.NoClientCert)
	if _, err := post(noCA(t, ""), s.URL); err == nil {
		t.Fatal("TLS 1.1 accepted")
	}
}

func TestNoCAFileBadPin(t *testing.T) {
	for _, pin := range []string{"abc", strings.Repeat("z", 64), strings.Repeat("a", 62)} {
		if _, err := transport.NewNoCAConfig(pin); err == nil {
			t.Fatalf("pin %q was accepted", pin)
		}
	}
}
