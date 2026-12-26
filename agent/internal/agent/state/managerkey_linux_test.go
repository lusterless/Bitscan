package state

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The manager key recorded on first use (TS §3.1 State, §3.2 Transport).
func TestManagerKey(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if _, _, err := s.ManagerKey(); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing file: %v", err)
	}
	key := strings.Repeat("ab", 32)
	if err := s.SaveManagerKey(key, "10.0.0.5:8443"); err != nil {
		t.Fatal(err)
	}
	if got, at, err := s.ManagerKey(); err != nil || got != key || at != "10.0.0.5:8443" {
		t.Fatalf("ManagerKey = %q at %q, %v", got, at, err)
	}
	st, err := os.Stat(filepath.Join(dir, "manager_key.sha256"))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v, %v", st, err)
	}
}
