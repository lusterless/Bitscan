// Tests for connecting without ca_file (TS §3.2 Transport, owner decision
// 2026-12-26): the manager's key is recorded while enrolling and no other key
// is accepted afterwards.
package transport_test

import (
	"crypto/tls"
	"errors"
	"io/fs"
	"log/slog"
	"strings"
	"testing"

	"bitscan.local/agent/internal/agent/transport"
)

type memKeys struct {
	key, at string
	loadErr error
	saveErr error
}

func (m *memKeys) ManagerKey() (string, string, error) {
	if m.loadErr != nil {
		return "", "", m.loadErr
	}
	if m.key == "" {
		return "", "", fs.ErrNotExist
	}
	return m.key, m.at, nil
}

func (m *memKeys) SaveManagerKey(k, at string) error {
	if m.saveErr != nil {
		return m.saveErr
	}
	m.key, m.at = k, at
	return nil
}

func firstUse(t *testing.T, url, pin string, k *memKeys, enrolling bool) *tls.Config {
	t.Helper()
	cfg, err := transport.NewFirstUseConfig(url, pin, k, transport.HostState{Enrolling: enrolling, Enrolled: true}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestFirstUse(t *testing.T) {
	p := newPKI(t)
	public := newLeaf(t, sysCA, local())
	publicOtherName := newLeaf(t, sysCA, leafOpt{dns: []string{"other.example"}})
	boom := errors.New("disk")
	cases := []struct {
		name      string
		srv       leaf
		pin       string
		keys      memKeys
		enrolling bool
		wantErr   error // nil with refused false: accepted
		refused   bool
		wantSaved string
	}{
		{name: "enrolling records an unknown key", srv: p.fromB, enrolling: true, wantSaved: pinOf(p.fromB.cert)},
		{name: "enrolling by IP with a certificate for another name", srv: p.wrongHost, enrolling: true, wantSaved: pinOf(p.wrongHost.cert)},
		{name: "public certificate for another name is recorded, not trusted by its CA", srv: publicOtherName, enrolling: true, wantSaved: pinOf(publicOtherName.cert)},
		{name: "enrolling with a public certificate records nothing", srv: public, enrolling: true},
		{name: "enrolled, public certificate, nothing recorded", srv: public},
		{name: "enrolled, unknown key, nothing recorded", srv: p.fromB, refused: true, wantErr: transport.ErrManagerUntrusted},
		{name: "recorded key matches", srv: p.fromB, keys: memKeys{key: pinOf(p.fromB.cert)}, wantSaved: pinOf(p.fromB.cert)},
		{name: "recorded key, expired certificate", srv: p.expired, keys: memKeys{key: pinOf(p.expired.cert)}, wantSaved: pinOf(p.expired.cert)},
		{name: "another key after enrolment", srv: p.good, keys: memKeys{key: pinOf(p.fromB.cert)}, refused: true, wantErr: transport.ErrManagerKeyChanged, wantSaved: pinOf(p.fromB.cert)},
		{name: "another key while enrolling again", srv: p.good, keys: memKeys{key: pinOf(p.fromB.cert)}, enrolling: true, refused: true, wantErr: transport.ErrManagerKeyChanged, wantSaved: pinOf(p.fromB.cert)},
		{name: "a public certificate does not replace a recorded key", srv: public, keys: memKeys{key: pinOf(p.fromB.cert)}, refused: true, wantErr: transport.ErrManagerKeyChanged, wantSaved: pinOf(p.fromB.cert)},
		{name: "configured pin matches a self-made certificate", srv: p.fromB, pin: strings.ToUpper(pinOf(p.fromB.cert))},
		{name: "configured pin wins over the recorded key", srv: p.good, pin: pinOf(p.good.cert), keys: memKeys{key: pinOf(p.fromB.cert)}, wantSaved: pinOf(p.fromB.cert)},
		{name: "configured pin mismatch while enrolling records nothing", srv: p.good, pin: pinOf(p.fromB.cert), enrolling: true, refused: true, wantErr: transport.ErrPinMismatch},
		{name: "configured pin mismatch with a public certificate", srv: public, pin: pinOf(p.fromB.cert), refused: true, wantErr: transport.ErrPinMismatch},
		{name: "unreadable store", srv: public, keys: memKeys{loadErr: boom}, enrolling: true, refused: true, wantErr: boom},
		{name: "corrupt recorded key", srv: p.fromB, keys: memKeys{key: "zz"}, enrolling: true, refused: true, wantSaved: "zz"},
		{name: "a key that cannot be saved is not trusted", srv: p.fromB, keys: memKeys{saveErr: boom}, enrolling: true, refused: true, wantErr: boom},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := newServer(t, tc.srv, 0, 0, tls.NoClientCert)
			keys := tc.keys
			_, err := post(firstUse(t, s.URL, tc.pin, &keys, tc.enrolling), s.URL)
			if (err != nil) != tc.refused {
				t.Fatalf("err = %v, want refused %v", err, tc.refused)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("err = %v, want %v", err, tc.wantErr)
			}
			if tc.refused && (s.calls.Load() != 0 || s.bodyBytes.Load() != 0) {
				t.Fatalf("handler reached: %d calls, %d body bytes", s.calls.Load(), s.bodyBytes.Load())
			}
			if keys.key != tc.wantSaved {
				t.Fatalf("recorded %q, want %q", keys.key, tc.wantSaved)
			}
		})
	}
}

// One process: the first manager met decides, whichever way it was trusted.
func TestFirstUseThenAnotherManager(t *testing.T) {
	p := newPKI(t)
	impostor := newServer(t, p.good, 0, 0, tls.NoClientCert)
	for name, first := range map[string]leaf{"self-made": p.fromB, "public": newLeaf(t, sysCA, local())} {
		t.Run(name, func(t *testing.T) {
			s := newServer(t, first, 0, 0, tls.NoClientCert)
			cfg := firstUse(t, s.URL, "", &memKeys{}, true)
			before := impostor.calls.Load()
			if _, err := post(cfg, s.URL); err != nil {
				t.Fatal(err)
			}
			if _, err := post(cfg, impostor.URL); err == nil || impostor.calls.Load() != before {
				t.Fatalf("a second manager key was accepted (err %v)", err)
			}
			if _, err := post(cfg, s.URL); err != nil {
				t.Fatalf("the first manager is now refused: %v", err)
			}
		})
	}
}

// The record disappears while the agent runs: nothing new is learned.
func TestFirstUseLearnsOnce(t *testing.T) {
	p := newPKI(t)
	first := newServer(t, p.fromB, 0, 0, tls.NoClientCert)
	other := newServer(t, p.good, 0, 0, tls.NoClientCert)
	for name, k := range map[string]*memKeys{"learned": {}, "already recorded": {key: pinOf(p.fromB.cert)}} {
		t.Run(name, func(t *testing.T) {
			cfg := firstUse(t, first.URL, "", k, true)
			if _, err := post(cfg, first.URL); err != nil {
				t.Fatal(err)
			}
			k.key = ""
			before := other.calls.Load()
			_, err := post(cfg, other.URL)
			if !errors.Is(err, transport.ErrManagerUntrusted) || k.key != "" || other.calls.Load() != before {
				t.Fatalf("a second key was learned (err %v, recorded %q)", err, k.key)
			}
			if !transport.IsVerifyError(err) {
				t.Fatal("the refusal is not a verify error")
			}
		})
	}
}

// A wrong manager address at install can be corrected, but only before the
// host has enrolled, and only by changing the address.
func TestFirstUseCorrectedAddress(t *testing.T) {
	p := newPKI(t)
	s := newServer(t, p.good, 0, 0, tls.NoClientCert)
	here := strings.TrimPrefix(s.URL, "https://")
	for _, tc := range []struct {
		name string
		at   string
		host transport.HostState
		ok   bool
	}{
		{"never enrolled, recorded at another address", "10.9.9.9:8443", transport.HostState{Enrolling: true}, true},
		{"never enrolled, recorded at this address", here, transport.HostState{Enrolling: true}, false},
		{"enrolling again", "10.9.9.9:8443", transport.HostState{Enrolling: true, Enrolled: true}, false},
		{"enrolled", "10.9.9.9:8443", transport.HostState{Enrolled: true}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			k := &memKeys{key: pinOf(p.fromB.cert), at: tc.at}
			cfg, err := transport.NewFirstUseConfig(s.URL, "", k, tc.host, slog.New(slog.DiscardHandler))
			if err != nil {
				t.Fatal(err)
			}
			_, err = post(cfg, s.URL)
			if (err == nil) != tc.ok || (!tc.ok && !errors.Is(err, transport.ErrManagerKeyChanged)) {
				t.Fatalf("err = %v, want accepted %v", err, tc.ok)
			}
			if tc.ok && (k.key != pinOf(p.good.cert) || k.at != here) {
				t.Fatalf("recorded %q at %q", k.key, k.at)
			}
		})
	}
}

// An enrolled host may reach the same manager at another address.
func TestFirstUseSameKeyAtAnotherAddress(t *testing.T) {
	p := newPKI(t)
	s := newServer(t, p.fromB, 0, 0, tls.NoClientCert)
	k := &memKeys{key: pinOf(p.fromB.cert), at: "mgr.example:8443"}
	if _, err := post(firstUse(t, s.URL, "", k, false), s.URL); err != nil {
		t.Fatal(err)
	}
}

func TestFirstUseRefusesOldTLS(t *testing.T) {
	p := newPKI(t)
	s := newServer(t, p.fromB, tls.VersionTLS10, tls.VersionTLS11, tls.NoClientCert)
	k := &memKeys{}
	if _, err := post(firstUse(t, s.URL, "", k, true), s.URL); err == nil || k.key != "" {
		t.Fatalf("TLS 1.1 accepted or its key recorded (err %v)", err)
	}
}

func TestFirstUseBadInput(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	if _, err := transport.NewFirstUseConfig("https://10.0.0.5:8443", "abc", &memKeys{}, transport.HostState{}, log); err == nil {
		t.Fatal("a short pin was accepted")
	}
	if _, err := transport.NewFirstUseConfig("https://", "", &memKeys{}, transport.HostState{}, log); err == nil {
		t.Fatal("a URL without a host was accepted")
	}
}
