package loops

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Every check of the real ClusterMAX 0.3.0 report parses to one of the four
// verdict words with its Observed value (TS §3.8).
func TestEveryCheckOfTheReportParses(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", "collector", "tests", "fixtures", "report-vm.txt"))
	if err != nil {
		t.Fatal(err)
	}
	report := string(raw)
	want := len(regexp.MustCompile(`(?m)^(PASS|FAIL|WARNING|SKIPPED|INFO)\s+.*\[[A-Za-z0-9_.-]+\]\s*$`).FindAllString(report, -1))
	got := parseCmaxChecks(raw)
	if len(got) != want || want < 50 {
		t.Fatalf("%d checks parsed, %d in the report", len(got), want)
	}
	for id, text := range got {
		word, _, _ := strings.Cut(text, " ")
		if !map[string]bool{"PASS": true, "FAIL": true, "WARNING": true, "n/a": true}[word] || !strings.Contains(text, " observed=") {
			t.Errorf("%s: %q", id, text)
		}
	}
	if parseCmaxHeader([]byte("no block")) != "MISSING no target block in the report" {
		t.Error("header without a block")
	}
	if cmaxErrorLine(findCmaxError([]byte("x\ncmax: error: boom\n")), 2) != "cmax: error: boom" || cmaxErrorLine("", 124) != "cmax exited 124" {
		t.Error("error line")
	}
}

// A huge line is never copied, and the text rules hold.
func TestCmaxReportTextRules(t *testing.T) {
	long := strings.Repeat("é", 100_000)
	report := "# ClusterMAX audit target\n  host: a\n  mode: k8s\n\n" +
		"FAIL  one [a.b]\n    Observed: x y\n    text\n\n    References:\n    [1] left out\n    Reproduce: z\n" +
		"PASS  one again [a.b]\n    Observed: ignored\n" +
		"SKIPPED  two [c]\n    " + long + "\n    Observed: late\nend\n    not c's"
	got := parseCmaxChecks([]byte(report))
	if len(got) != 2 || got["a.b"] != "FAIL observed=x y\ntext\nReproduce: z" {
		t.Fatalf("%d checks, a.b = %q", len(got), got["a.b"])
	}
	if c := got["c"]; !strings.HasPrefix(c, "n/a observed=late\né") || len([]rune(c)) != cmaxReply || strings.ContainsRune(c, '\uFFFD') {
		t.Fatalf("c = %.60q, %d characters", c, len([]rune(c)))
	}
	if h := parseCmaxHeader([]byte(report)); h != "host: a; mode: k8s" {
		t.Fatalf("header %q", h)
	}
}
