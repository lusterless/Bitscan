package inventory_test

// TASK-269 TEST (TP-M12-14): the process collector over fs.FS and
// UnitFromCgroup. Checks CHK-M12-258 to CHK-M12-266, CHK-M12-087 and
// CHK-M12-277 of tests/m12/test-plan.md, from TS §3.4 L241-L242, L247 and the
// agreed answers #163 (a), (b), (c), (e), (f), (g), (h) and #164
// (work/open-questions.md, 2026-12-10). The /proc file formats are written
// here from proc(5), not from the code.

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"testing/fstest"
	"time"
	"unicode/utf8"

	"bitscan.local/agent/internal/inventory"
)

const btime = 1765353600 // 2025-12-10T08:00:00Z

// statLine is a /proc/<pid>/stat line: pid (comm) state ppid ... with
// starttime as field 22 and 52 fields in all.
func statLine(pid int, comm string, ppid int, start int64) string {
	f := make([]string, 52)
	f[0], f[1], f[2], f[3] = strconv.Itoa(pid), "("+comm+")", "S", strconv.Itoa(ppid)
	for i := 4; i < 52; i++ {
		f[i] = strconv.Itoa(i * 11) // distinct junk numbers in the other fields
	}
	f[21] = strconv.FormatInt(start, 10)
	return strings.Join(f, " ") + "\n"
}

func statusFile(name string, uids string) string {
	return "Name:\t" + name + "\nUmask:\t0022\nState:\tS (sleeping)\nTgid:\t1\nPid:\t1\nPPid:\t0\nUid:\t" + uids + "\nGid:\t0\t0\t0\t0\n"
}

func auxv(pairs ...uint64) []byte {
	b := make([]byte, 0, 8*len(pairs))
	for _, p := range pairs {
		b = binary.NativeEndian.AppendUint64(b, p)
	}
	return b
}

func topStat() string {
	return "cpu  1 2 3 4\ncpu0 1 2 3 4\nintr 1\nctxt 2\nbtime " + strconv.Itoa(btime) + "\nprocesses 9\n"
}

type pdef struct {
	pid, ppid int
	comm      string
	uids      string
	start     int64
	cgroup    string
}

func procFS(hz uint64, ps ...pdef) fstest.MapFS {
	m := fstest.MapFS{
		"stat":         {Data: []byte(topStat())},
		"self/auxv":    {Data: auxv(6, 4096, 17, hz, 0, 0)},
		"self/cmdline": {Data: []byte("SECRET-CANARY")},
		"sys/kernel":   {Data: []byte("x")},
		"meminfo":      {Data: []byte("MemTotal: 1 kB\n")},
	}
	for _, p := range ps {
		d := strconv.Itoa(p.pid) + "/"
		m[d+"stat"] = &fstest.MapFile{Data: []byte(statLine(p.pid, p.comm, p.ppid, p.start))}
		m[d+"status"] = &fstest.MapFile{Data: []byte(statusFile(p.comm, p.uids))}
		m[d+"cgroup"] = &fstest.MapFile{Data: []byte(p.cgroup)}
		m[d+"cmdline"] = &fstest.MapFile{Data: []byte("/bin/x --password=SECRET-CANARY")}
		m[d+"environ"] = &fstest.MapFile{Data: []byte("TOKEN=SECRET-CANARY\x00")}
	}
	return m
}

func fixture() []pdef {
	return []pdef{
		{1, 0, "systemd", "0\t0\t0\t0", 100, "0::/init.scope\n"},
		{2, 0, "kthreadd", "0\t0\t0\t0", 200, "0::/\n"},
		{3, 2, "rcu_gp", "0\t0\t0\t0", 300, "0::/\n"},
		{57, 2, "kworker/0:1-events", "0\t0\t0\t0", 400, "0::/\n"},
		{400, 1, "sshd", "0\t0\t0\t0", 1234, "0::/system.slice/ssh.service\n"},
		{401, 400, "bash", "1000\t1000\t1000\t1000", 99999, "0::/user.slice/user-1000.slice/session-3.scope\n"},
		{9000, 401, "a) (b", "1000\t0\t0\t0", 360000, "12:pids:/x\n0::/user.slice/user-1000.slice/user@1000.service/app.slice/foo.service\n"},
	}
}

func up(s string) *string { return &s }

func at(ticks, hz int64) time.Time { return time.Unix(btime+ticks/hz, 0).UTC() }

// ---------------------------------------------------------------- CHK-M12-258

func TestListProcessesFixture(t *testing.T) {
	got, err := inventory.ListProcesses(context.Background(), procFS(100, fixture()...))
	if err != nil {
		t.Fatal(err)
	}
	want := []inventory.Process{
		{PID: 1, PPID: 0, UID: 0, Comm: "systemd", StartedAt: at(100, 100), SystemdUnit: up("init.scope")},
		{PID: 400, PPID: 1, UID: 0, Comm: "sshd", StartedAt: at(1234, 100), SystemdUnit: up("ssh.service")},
		{PID: 401, PPID: 400, UID: 1000, Comm: "bash", StartedAt: at(99999, 100), SystemdUnit: up("session-3.scope")},
		{PID: 9000, PPID: 401, UID: 1000, Comm: "a) (b", StartedAt: at(360000, 100), SystemdUnit: up("foo.service")},
	}
	assertProcs(t, got, want)
	if got[3].StartedAt.Format(time.RFC3339) != "2025-12-10T09:00:00Z" {
		t.Errorf("started_at %s", got[3].StartedAt.Format(time.RFC3339))
	}
}

func assertProcs(t *testing.T, got, want []inventory.Process) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%d processes, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		g, w := got[i], want[i]
		gu, wu := "<nil>", "<nil>"
		if g.SystemdUnit != nil {
			gu = *g.SystemdUnit
		}
		if w.SystemdUnit != nil {
			wu = *w.SystemdUnit
		}
		if g.PID != w.PID || g.PPID != w.PPID || g.UID != w.UID || g.Comm != w.Comm || !g.StartedAt.Equal(w.StartedAt) || gu != wu {
			t.Errorf("item %d\n got %+v unit %s\nwant %+v unit %s", i, g, gu, w, wu)
		}
		if g.StartedAt.Location() != time.UTC || g.StartedAt.Nanosecond() != 0 {
			t.Errorf("item %d: started_at %v not UTC whole seconds", i, g.StartedAt)
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-259

func TestCommEdgeCases(t *testing.T) {
	for _, c := range []struct{ raw, want string }{
		{"a) (b", "a) (b"},
		{"x (y) z", "x (y) z"},
		{"two  spaces", "two  spaces"},
		{")", ")"},
		{"end)", "end)"},
		{"(", "("},
		{"123456789012345", "123456789012345"},
		{"a) 2 99 (b", "a) 2 99 (b"}, // numbers inside comm must not become ppid
		{"bad\xff\xfeend", "bad\uFFFD\uFFFDend"},
		{strings.Repeat("é", 17), strings.Repeat("é", 16)},
		{strings.Repeat("x", 15) + "é", strings.Repeat("x", 15) + "é"},
		{strings.Repeat("x", 16) + "é", strings.Repeat("x", 16)},
		{"日本語のプロセス名前が長いですね", "日本語のプロセス名前が長いですね"}, // 16 characters, 48 bytes
		{"\xe6\x97", "\uFFFD\uFFFD"}, // a cut multibyte character
	} {
		t.Run(fmt.Sprintf("%q", c.raw), func(t *testing.T) {
			got, err := inventory.ListProcesses(context.Background(), procFS(100, pdef{77, 5, c.raw, "0\t0\t0\t0", 500, "0::/\n"}))
			if err != nil || len(got) != 1 {
				t.Fatalf("%v %v", got, err)
			}
			p := got[0]
			if p.Comm != c.want || !utf8.ValidString(p.Comm) || utf8.RuneCountInString(p.Comm) > 16 {
				t.Errorf("comm %q, want %q", p.Comm, c.want)
			}
			// ppid and starttime come from after the last ")".
			if p.PPID != 5 || !p.StartedAt.Equal(at(500, 100)) {
				t.Errorf("ppid %d started %v: read before the last ')'", p.PPID, p.StartedAt)
			}
		})
	}
}

// ---------------------------------------------------------------- CHK-M12-260

func TestRealUID(t *testing.T) {
	for uids, want := range map[string]uint32{
		"1000\t0\t0\t0":           1000,
		"0\t1000\t1000\t1000":     0,
		"4294967295\t0\t0\t0":     4294967295,
		"65534 65534 65534 65534": 65534,
	} {
		got, err := inventory.ListProcesses(context.Background(), procFS(100, pdef{10, 1, "x", uids, 1, ""}))
		if err != nil || len(got) != 1 || got[0].UID != want {
			t.Errorf("Uid: %q → %v %v, want %d", uids, got, err, want)
		}
	}
	for _, bad := range []string{"", "x\t0", "4294967296\t0\t0\t0", "-1\t0"} {
		if _, err := inventory.ListProcesses(context.Background(), procFS(100, pdef{10, 1, "x", bad, 1, ""})); err == nil {
			t.Errorf("Uid: %q accepted", bad)
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-261

func TestStartedAtTickRate(t *testing.T) {
	p := pdef{10, 1, "x", "0\t0\t0\t0", 12345, ""}
	check := func(name string, m fstest.MapFS, hz int64) {
		t.Helper()
		got, err := inventory.ListProcesses(context.Background(), m)
		if err != nil || len(got) != 1 {
			t.Fatalf("%s: %v %v", name, got, err)
		}
		s := got[0].StartedAt
		lo, hi := time.Unix(btime+12345/hz, 0), time.Unix(btime+(12345+hz-1)/hz, 0)
		if s.Before(lo) || s.After(hi) || s.Nanosecond() != 0 || s.Location() != time.UTC {
			t.Errorf("%s: started_at %v, want whole seconds in [%v, %v] UTC at %d Hz", name, s, lo.UTC(), hi.UTC(), hz)
		}
		if f := s.Format(time.RFC3339); !strings.HasSuffix(f, "Z") {
			t.Errorf("%s: %s", name, f)
		}
	}
	check("100 Hz", procFS(100, p), 100)
	check("250 Hz", procFS(250, p), 250)
	m := procFS(100, p)
	m["self/auxv"] = &fstest.MapFile{Data: auxv(6, 4096, 0, 0)}
	check("no AT_CLKTCK", m, 100)
	m = procFS(100, p)
	m["self/auxv"] = &fstest.MapFile{Data: auxv(6, 4096, 0, 0, 17, 250)} // after AT_NULL: not read
	check("AT_CLKTCK after AT_NULL", m, 100)
	m = procFS(100, p)
	delete(m, "self/auxv")
	check("auxv missing", m, 100)
	m = procFS(100, p)
	m["self/auxv"] = &fstest.MapFile{Data: auxv(17, 0, 0, 0)}
	check("AT_CLKTCK 0", m, 100)
	m = procFS(100, p)
	m["self/auxv"] = &fstest.MapFile{Data: []byte{17, 0, 0}}
	check("auxv cut short", m, 100)
	// A missing or bad btime fails the source.
	for name, top := range map[string]string{"no btime": "cpu 1\n", "bad btime": "btime x\n", "negative": "btime -5\n"} {
		m = procFS(100, p)
		m["stat"] = &fstest.MapFile{Data: []byte(top)}
		if got, err := inventory.ListProcesses(context.Background(), m); err == nil || got != nil {
			t.Errorf("%s: %v %v", name, got, err)
		}
	}
	// A start past 9999-12-31 fails the source instead of an unencodable time.
	if got, err := inventory.ListProcesses(context.Background(), procFS(1, pdef{10, 1, "x", "0\t0\t0\t0", 1 << 40, ""})); err == nil || got != nil {
		t.Errorf("year > 9999: %v %v", got, err)
	}
}

// ---------------------------------------------------------------- CHK-M12-262

// faultFS returns err for one path (on Stat and Open) and serves the rest.
type faultFS struct {
	fs.FS
	path string
	err  error
}

func (f faultFS) Open(name string) (fs.File, error) {
	if name == f.path {
		return nil, &fs.PathError{Op: "open", Path: name, Err: f.err}
	}
	return f.FS.Open(name)
}

func (f faultFS) Stat(name string) (fs.FileInfo, error) {
	if name == f.path {
		return nil, &fs.PathError{Op: "stat", Path: name, Err: f.err}
	}
	return fs.Stat(f.FS, name)
}

func TestVanishedAndFailedPids(t *testing.T) {
	base := procFS(100, fixture()...)
	for _, file := range []string{"stat", "status", "cgroup"} {
		for _, e := range []error{fs.ErrNotExist, syscall.ENOENT, syscall.ESRCH} {
			got, err := inventory.ListProcesses(context.Background(), faultFS{base, "400/" + file, e})
			if err != nil {
				t.Errorf("400/%s %v: source failed: %v", file, e, err)
				continue
			}
			pids := []int32{}
			for _, p := range got {
				pids = append(pids, p.PID)
			}
			if !slices.Equal(pids, []int32{1, 401, 9000}) {
				t.Errorf("400/%s %v: pids %v, want 400 skipped and the rest kept", file, e, pids)
			}
		}
		for _, e := range []error{syscall.EACCES, syscall.EIO, fs.ErrPermission} {
			got, err := inventory.ListProcesses(context.Background(), faultFS{base, "9000/" + file, e})
			if err == nil || got != nil || !errors.Is(err, e) {
				t.Errorf("9000/%s %v: got %v err %v, want the whole source to fail with the cause", file, e, got, err)
				continue
			}
			noProcessData(t, err)
		}
	}
	// A malformed stat or status, a FIFO, an oversize file, an unreadable
	// directory list or top-level stat: the whole source fails.
	bad := map[string]func(fstest.MapFS){
		"stat without )": func(m fstest.MapFS) { m["9000/stat"].Data = []byte("9000 (a) S") },
		"stat no (":      func(m fstest.MapFS) { m["9000/stat"].Data = []byte("9000 a) S 1 2 3") },
		"stat short":     func(m fstest.MapFS) { m["9000/stat"].Data = []byte("9000 (a) S 1 2 3 4 5\n") },
		"stat ppid x": func(m fstest.MapFS) {
			m["9000/stat"].Data = []byte(strings.Replace(statLine(9000, "a", 0, 1), " S 0 ", " S x ", 1))
		},
		"stat starttime -1":  func(m fstest.MapFS) { m["9000/stat"].Data = []byte(statLine(9000, "a", 1, -1)) },
		"status without Uid": func(m fstest.MapFS) { m["9000/status"].Data = []byte("Name:\ta\n") },
		"stat is a FIFO":     func(m fstest.MapFS) { m["9000/stat"].Mode = fs.ModeNamedPipe },
		"status 1 MiB + 1": func(m fstest.MapFS) {
			m["9000/status"].Data = []byte(statusFile("a", "0\t0\t0\t0") + strings.Repeat("x", 1<<20))
		},
		"top stat missing": func(m fstest.MapFS) { delete(m, "stat") },
	}
	for name, mut := range bad {
		m := procFS(100, fixture()...)
		mut(m)
		got, err := inventory.ListProcesses(context.Background(), m)
		if err == nil || got != nil {
			t.Errorf("%s: got %d items, err %v; want the source to fail", name, len(got), err)
			continue
		}
		noProcessData(t, err)
	}
	if _, err := inventory.ListProcesses(context.Background(), faultFS{base, ".", syscall.EACCES}); !errors.Is(err, syscall.EACCES) {
		t.Errorf("unreadable /proc: %v", err)
	}
}

// noProcessData: error texts carry a short class only, never a path, pid or
// process name (#163 (h)).
func noProcessData(t *testing.T, err error) {
	t.Helper()
	s := err.Error()
	if !strings.HasPrefix(s, "procs: ") || strings.ContainsAny(s, "0123456789") || strings.Contains(s, "a) (b") ||
		strings.Contains(s, "/stat") || strings.Contains(s, "/status") || strings.Contains(s, "/cgroup") || len(s) > 80 {
		t.Errorf("error text %q carries process data or is not a short class", s)
	}
}

// ---------------------------------------------------------------- CHK-M12-263

// recFS records every name the collector asks for, whatever the method.
type recFS struct {
	fs.FS
	seen map[string]int
}

func (r *recFS) Open(name string) (fs.File, error) { r.seen[name]++; return r.FS.Open(name) }
func (r *recFS) Stat(name string) (fs.FileInfo, error) {
	r.seen[name]++
	return fs.Stat(r.FS, name)
}
func (r *recFS) ReadDir(name string) ([]fs.DirEntry, error) {
	r.seen[name]++
	return fs.ReadDir(r.FS, name)
}
func (r *recFS) ReadFile(name string) ([]byte, error) {
	r.seen[name]++
	return fs.ReadFile(r.FS, name)
}

var allowedPath = regexp.MustCompile(`^(\.|stat|self/auxv|[1-9][0-9]*/(stat|status|cgroup))$`)

func disallowed(seen map[string]int) []string {
	var bad []string
	for p := range seen {
		if !allowedPath.MatchString(p) {
			bad = append(bad, p)
		}
	}
	slices.Sort(bad)
	return bad
}

func TestOnlyAllowedProcPathsAreOpened(t *testing.T) {
	big := []pdef{{2, 0, "kthreadd", "0\t0\t0\t0", 1, "0::/\n"}}
	for i := 1; i <= 6000; i++ {
		if i != 2 {
			big = append(big, pdef{i, 1, "p" + strconv.Itoa(i), "0\t0\t0\t0", int64(i), "0::/system.slice/a.service\n"})
		}
	}
	for name, m := range map[string]fstest.MapFS{"fixture": procFS(100, fixture()...), "6000 pids": procFS(100, big...)} {
		r := &recFS{FS: m, seen: map[string]int{}}
		got, err := inventory.ListProcesses(context.Background(), r)
		if err != nil || len(got) == 0 {
			t.Fatalf("%s: %d %v", name, len(got), err)
		}
		if bad := disallowed(r.seen); len(bad) > 0 {
			t.Errorf("%s: opened outside the allowed set: %v", name, bad)
		}
		for _, p := range []string{".", "stat", "self/auxv", "1/stat", "1/status", "1/cgroup"} {
			if r.seen[p] == 0 {
				t.Errorf("%s: %s never read (the recorder is not seeing the calls)", name, p)
			}
		}
		for _, p := range got {
			if strings.Contains(p.Comm, "SECRET") || (p.SystemdUnit != nil && strings.Contains(*p.SystemdUnit, "SECRET")) {
				t.Errorf("%s: canary reached an item: %+v", name, p)
			}
		}
	}
	// The check itself can fail: a planted cmdline read through the same
	// wrapper is reported.
	r := &recFS{FS: procFS(100, fixture()...), seen: map[string]int{}}
	if _, err := inventory.ListProcesses(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	_, _ = fs.ReadFile(r, "400/cmdline")
	_, _ = fs.ReadFile(r, "self/environ")
	if bad := disallowed(r.seen); !slices.Equal(bad, []string{"400/cmdline", "self/environ"}) {
		t.Errorf("planted reads not caught: %v", bad)
	}
}

// ---------------------------------------------------------------- CHK-M12-264

func TestTruncationAndCancel(t *testing.T) {
	if inventory.MaxProcesses != 5000 {
		t.Fatalf("MaxProcesses = %d", inventory.MaxProcesses)
	}
	tree := func(users int) fstest.MapFS {
		ps := []pdef{{2, 0, "kthreadd", "0\t0\t0\t0", 1, ""}}
		for k := 0; k < 300; k++ { // kernel threads, high and low pids: never counted
			ps = append(ps, pdef{100000 + k, 2, "kworker", "0\t0\t0\t0", 1, ""})
		}
		for i := 1; len(ps) < users+301; i++ {
			if i == 2 {
				continue
			}
			ps = append(ps, pdef{i * 3, 1, "u", "0\t0\t0\t0", 1, ""})
		}
		return procFS(100, ps...)
	}
	for _, n := range []int{5000, 5001} {
		all, err := inventory.ListProcesses(context.Background(), tree(n))
		if err != nil || len(all) != n {
			t.Fatalf("%d users: %d %v", n, len(all), err)
		}
		got, tr := inventory.SelectProcesses(all, inventory.MaxProcesses)
		if tr != (n > 5000) || len(got) != 5000 {
			t.Errorf("%d users: kept %d truncated %v", n, len(got), tr)
		}
		if !slices.IsSortedFunc(got, func(a, b inventory.Process) int { return int(a.PID) - int(b.PID) }) || got[0].PID != 3 || got[4999].PID != 15003 {
			t.Errorf("%d users: not the first 5000 by pid (first %d last %d)", n, got[0].PID, got[len(got)-1].PID)
		}
	}
	if got, tr := inventory.SelectProcesses(nil, inventory.MaxProcesses); len(got) != 0 || tr {
		t.Errorf("empty: %v %v", got, tr)
	}
	// Cancelled before the walk, and cancelled during it.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := inventory.ListProcesses(ctx, procFS(100, fixture()...)); !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("cancelled: %v %v", got, err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	c := &cancelFS{FS: procFS(100, fixture()...), at: "400/stat", cancel: cancel}
	if got, err := inventory.ListProcesses(ctx, c); !errors.Is(err, context.Canceled) || got != nil {
		t.Errorf("cancelled mid-walk: %v %v", got, err)
	}
	// The current pid may finish; no other pid is touched after the cancel.
	for _, n := range c.afterNames {
		if !strings.HasPrefix(n, "400/") {
			t.Errorf("%s read after the cancel", n)
		}
	}
}

type cancelFS struct {
	fs.FS
	at         string
	cancel     func()
	done       bool
	afterNames []string
}

func (c *cancelFS) Open(name string) (fs.File, error) {
	if c.done {
		c.afterNames = append(c.afterNames, name)
	}
	if name == c.at {
		c.cancel()
		c.done = true
	}
	return c.FS.Open(name)
}

// ---------------------------------------------------------------- CHK-M12-265

func TestUnitFromCgroup(t *testing.T) {
	long255 := strings.Repeat("a", 247) + ".service"
	long256 := strings.Repeat("a", 248) + ".service"
	for in, want := range map[string]string{
		"0::/system.slice/nginx.service\n":                                         "nginx.service",
		"0::/user.slice/user-1000.slice/session-3.scope\n":                         "session-3.scope",
		"0::/user.slice/user-1000.slice/user@1000.service/app.slice/foo.service\n": "foo.service",
		"0::/system.slice/docker-0123456789abcdef.scope\n":                         "docker-0123456789abcdef.scope",
		"0::/init.scope\n":                   "init.scope",
		"0::/init.scope":                     "init.scope",
		"0::/\n":                             "",
		"":                                   "",
		"0::/system.slice/foo.service.d\n":   "",
		"0::/system.slice/foo.service.d/x\n": "",
		"0::/system.slice\n":                 "",
		"0::/user.slice/user@1000.service/app.slice\n":                                 "user@1000.service",
		"0::/system.slice/" + long255 + "\n":                                           long255,
		"0::/system.slice/" + long256 + "\n":                                           "",
		"12:pids:/system.slice/a.service\n1:name=systemd:/system.slice/cron.service\n": "cron.service",
		"1:name=systemd:/system.slice/cron.service\n0::/system.slice/ssh.service\n":    "ssh.service",
		"0::/system.slice/ssh.service\n1:name=systemd:/system.slice/cron.service\n":    "ssh.service",
		"12:pids:/system.slice/a.service\n3:cpu,cpuacct:/system.slice/b.service\n":     "",
		"0::/system.slice/containerd.service/kubepods-pod1.slice/cri-abc.scope\n":      "cri-abc.scope",
		"0::/system.slice/a.service/x.slice/../b.service\n":                            "b.service",
		"garbage\nmore garbage\n":                                                      "",
		"0:x:/a.service\n":                                                             "",
	} {
		got := inventory.UnitFromCgroup(in)
		switch {
		case want == "" && got != nil:
			t.Errorf("%q → %q, want null", in, *got)
		case want != "" && (got == nil || *got != want):
			t.Errorf("%q → %v, want %q", in, got, want)
		}
	}
}

// ---------------------------------------------------------------- CHK-M12-266

func TestListProcessesRealProc(t *testing.T) {
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc on this platform") // Linux CI never skips: /proc exists
	}
	got, err := inventory.ListProcesses(context.Background(), os.DirFS("/proc"))
	if err != nil {
		t.Fatal(err)
	}
	self := int32(os.Getpid()) //nolint:gosec // a pid fits in int32 on Linux
	comm, err := os.ReadFile("/proc/self/comm")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Second)
	var sawSelf, sawOne bool
	for _, p := range got {
		if p.PID == 2 || p.PPID == 2 {
			t.Errorf("kernel thread kept: %+v", p)
		}
		if p.StartedAt.After(now) || p.StartedAt.Year() < 2000 {
			t.Errorf("started_at %v for pid %d", p.StartedAt, p.PID)
		}
		if p.PID == self {
			sawSelf = true
			if want := strings.TrimSuffix(string(comm), "\n"); p.Comm != want {
				t.Errorf("own comm %q, want %q", p.Comm, want)
			}
			if p.UID != uint32(os.Getuid()) { //nolint:gosec // a uid is a uint32 on Linux
				t.Errorf("own uid %d", p.UID)
			}
		}
		if p.PID == 1 {
			sawOne = true
		}
	}
	if !sawSelf || !sawOne {
		t.Errorf("pid 1 seen %v, own pid %d seen %v (%d items)", sawOne, self, sawSelf, len(got))
	}
	if !slices.IsSortedFunc(got, func(a, b inventory.Process) int { return int(a.PID) - int(b.PID) }) {
		t.Error("not in pid order")
	}
}

// ---------------------------------------------------------------- CHK-M12-087

func FuzzProcFiles(f *testing.F) {
	f.Add(statLine(42, "a) (b", 1, 100), statusFile("a", "0\t0\t0\t0"), "0::/system.slice/a.service\n")
	f.Add("42 ()", "Uid:", "")
	f.Add("42 (x) S 1", "Uid:\t-1", "1:name=systemd:/x.scope")
	f.Fuzz(func(t *testing.T, stat, status, cgroup string) {
		m := procFS(100)
		m["42/stat"] = &fstest.MapFile{Data: []byte(stat)}
		m["42/status"] = &fstest.MapFile{Data: []byte(status)}
		m["42/cgroup"] = &fstest.MapFile{Data: []byte(cgroup)}
		got, err := inventory.ListProcesses(context.Background(), m)
		if err != nil {
			if got != nil {
				t.Fatalf("error %v with items", err)
			}
			return
		}
		for _, p := range got {
			if p.PID != 42 {
				t.Fatalf("wrong pid %d", p.PID)
			}
			if p.PPID == 2 || p.PPID < 0 || !utf8.ValidString(p.Comm) || utf8.RuneCountInString(p.Comm) > 16 {
				t.Fatalf("bad item %+v", p)
			}
			if p.StartedAt.Year() > 9999 || p.StartedAt.Location() != time.UTC {
				t.Fatalf("started_at %v", p.StartedAt)
			}
		}
		if u := inventory.UnitFromCgroup(cgroup); u != nil {
			if len(*u) > 255 || strings.Contains(*u, "/") || !strings.HasSuffix(*u, ".service") && !strings.HasSuffix(*u, ".scope") {
				t.Fatalf("unit %q", *u)
			}
		}
	})
}

// ---------------------------------------------------------------- CHK-M12-277

// No non-test Go file of the inventory or agent packages names the command
// line or the environment block as a whole word (REQ-300 (4); lead decision
// 2026-12-10: whole words, so "environment" does not count).
func TestNoCmdlineOrEnvironInSources(t *testing.T) {
	word := regexp.MustCompile(`\b(cmdline|environ)\b`)
	n := 0
	for _, root := range []string{".", filepath.Join("..", "agent")} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return nil
			}
			n++
			b, err := os.ReadFile(p) //nolint:gosec // repository source files
			if err != nil {
				return err
			}
			for i, line := range strings.Split(string(b), "\n") {
				if word.MatchString(line) {
					t.Errorf("%s:%d: %s", p, i+1, strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if n < 10 {
		t.Fatalf("only %d files scanned", n)
	}
	if !word.MatchString("read /proc/1/cmdline") || word.MatchString("the environment") {
		t.Fatal("whole-word pattern broken")
	}
}
