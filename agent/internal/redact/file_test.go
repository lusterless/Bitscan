package redact

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func TestApplyFileRedactsTheWholeFile(t *testing.T) {
	s, err := Compile([]string{`password=\S+`})
	if err != nil {
		t.Fatal(err)
	}
	// Past every per-stream cap: the secret at the end is still redacted.
	data := append(bytes.Repeat([]byte("x"), 3*ReadLimit), []byte("\npassword=hunter2\n")...)
	got, cut := s.ApplyFile(data, 64<<20)
	if cut || bytes.Contains(got, []byte("hunter2")) || !bytes.HasSuffix(got, []byte("\n"+Marker+"\n")) {
		t.Fatalf("cut %v, tail %q", cut, got[len(got)-30:])
	}
}

func TestApplyFileCutOffKeyAndUTF8(t *testing.T) {
	s, _ := Compile(nil)
	got, _ := s.ApplyFile([]byte("ok \xff\n-----BEGIN RSA PRIVATE KEY-----\nMIIE"), 1<<20)
	if string(got) != "ok �\n"+Marker {
		t.Fatalf("got %q", got)
	}
}

func TestApplyFileCutsAtARuneBoundary(t *testing.T) {
	s, _ := Compile(nil)
	got, cut := s.ApplyFile([]byte("aé"), 2)
	if !cut || string(got) != "a" {
		t.Fatalf("got %q cut %v", got, cut)
	}
	got, cut = s.ApplyFile([]byte("abc"), 3)
	if cut || string(got) != "abc" {
		t.Fatalf("got %q cut %v", got, cut)
	}
}

func TestApplyFileFailsClosedOnGrowth(t *testing.T) {
	s, _ := Compile([]string{`a`})
	got, _ := s.ApplyFile(bytes.Repeat([]byte("a"), GrowthLimit), 64<<20)
	if string(got) != Marker {
		t.Fatalf("got %d bytes", len(got))
	}
}

// ApplyFile works in place; its result is what copying step by step gives,
// with and without spare capacity.
func TestApplyFileInPlaceMatchesCopying(t *testing.T) {
	s, err := Compile([]string{`a+`, `\bk=\S+`, `(?s)<.*?>`, `é`})
	if err != nil {
		t.Fatal(err)
	}
	words := []string{"a", "aaaaaaaaaaaaaaaaaaaa", "k=secret-value-longer", "k=1", " ", "\n", "<x\ny>", "é", "\xff", "\xff\xfe", "\xe2\x82", "z", "[REDACTED]", "-----BEGIN PRIVATE KEY-----", "-----END PRIVATE KEY-----"}
	rnd := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // G404: test data, not a secret
	for range 20_000 {
		var in []byte
		for range rnd.IntN(12) {
			in = append(in, words[rnd.IntN(len(words))]...)
		}
		want := bytes.ToValidUTF8(in, replacement)
		for _, re := range s.res {
			want = re.ReplaceAllLiteral(want, marker)
		}
		want = cutOff(want)
		for _, spare := range []int{0, 7, 4096} {
			buf := append(make([]byte, 0, len(in)+spare), in...)
			if got, cut := s.ApplyFile(buf, 1<<20); cut || !bytes.Equal(got, want) {
				t.Fatalf("spare %d: %q gave %q, want %q", spare, in, got, want)
			}
		}
	}
}
