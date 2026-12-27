package loops

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

// The ClusterMAX report as cmax-helper returns it (TS §3.8): one verdict
// line per check, then its indented text.
var (
	cmaxVerdict = regexp.MustCompile(`^(PASS|FAIL|WARNING|SKIPPED|INFO)\s+.*\[([A-Za-z0-9_.-]+)\]\s*$`)
	cmaxError   = regexp.MustCompile(`(?m)^cmax: error: .*$`)
	// A ClusterMAX SKIPPED is "not applicable" (owner decision): shown as n/a.
	cmaxToken = map[string]string{"PASS": "PASS", "FAIL": "FAIL", "WARNING": "WARNING", "SKIPPED": "n/a", "INFO": "PASS"}
)

var newline = []byte{'\n'}

// cmaxReply caps one check's text, in characters.
const cmaxReply = 4000

// maxText is more bytes than cmaxReply characters can take. Longer pieces are
// cut to it, so a huge line is never copied.
const maxText = 4 * (cmaxReply + 1)

// cmaxNoHeader is the header check's text when the report has no target block.
const cmaxNoHeader = "MISSING no target block in the report"

// cmaxReport is what the results need from the report and the run log, so
// neither file is kept in memory.
type cmaxReport struct {
	checks    map[string]string
	header    string
	errorLine string // the log's "cmax: error:" line, or empty
}

// text copies at most maxText bytes of b.
func text(b []byte) string { return string(b[:min(len(b), maxText)]) }

// parseCmaxChecks returns every check of the report as
// "<VERDICT> observed=<value>" followed by its own text (description,
// Reproduce, Recommendation; References are left out).
func parseCmaxChecks(report []byte) map[string]string {
	out := map[string]string{}
	for line, rest, more := bytes.Cut(report, newline); ; line, rest, more = bytes.Cut(rest, newline) {
		if m := cmaxVerdict.FindSubmatch(line); m != nil && len(m[2]) <= maxText {
			if _, dup := out[string(m[2])]; !dup {
				out[string(m[2])] = checkText(string(m[1]), rest)
			}
		}
		if !more {
			return out
		}
	}
}

// checkText is one check's reply; rest is the report after its verdict line.
func checkText(verdict string, rest []byte) string {
	observed, details, size, inRefs := "", []string{}, 0, false
	for more := true; more; {
		var detail []byte
		detail, rest, more = bytes.Cut(rest, newline)
		if cmaxVerdict.Match(detail) || (len(detail) > 0 && detail[0] != ' ') {
			break
		}
		s := bytes.TrimSpace(detail)
		switch {
		case len(s) == 0:
			continue
		case bytes.HasPrefix(s, []byte("References:")):
			inRefs = true
			continue
		case inRefs && s[0] == '[':
			continue
		}
		inRefs = false
		if v, ok := bytes.CutPrefix(s, []byte("Observed:")); ok && observed == "" {
			observed = text(bytes.TrimSpace(v))
			continue
		}
		if size < maxText {
			details = append(details, text(s))
			size += len(s) + 1
		}
	}
	reply := cmaxToken[verdict] + " observed=" + observed
	if len(details) > 0 {
		reply += "\n" + strings.Join(details, "\n")
	}
	return capRunes(reply, cmaxReply)
}

// parseCmaxHeader is the target block cmax prints before it starts.
func parseCmaxHeader(report []byte) string {
	var block []string
	started, size := false, 0
	for more := true; more; {
		var line []byte
		line, report, more = bytes.Cut(report, newline)
		if bytes.HasPrefix(line, []byte("# ClusterMAX audit target")) {
			started = true
			continue
		}
		if started {
			if !bytes.HasPrefix(line, []byte("  ")) || size >= maxText {
				break
			}
			s := bytes.TrimSpace(line)
			block = append(block, text(s))
			size += len(s) + 1
		}
	}
	if len(block) == 0 {
		return cmaxNoHeader
	}
	return capRunes(strings.Join(block, "; "), cmaxReply)
}

// findCmaxError is the "cmax: error:" line of the run log, or empty.
func findCmaxError(log []byte) string { return text(cmaxError.Find(log)) }

// cmaxErrorLine is the run's error: the line found in its log, or the exit
// code.
func cmaxErrorLine(found string, exitCode int64) string {
	if found != "" {
		return found
	}
	return "cmax exited " + strconv.FormatInt(exitCode, 10)
}

func capRunes(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n])
	}
	return s
}
