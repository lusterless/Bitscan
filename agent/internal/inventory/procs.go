package inventory

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"math/bits"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// Process collection (TS §3.4, REQ-300, #163, #164). Per pid only the stat,
// status and cgroup files are opened, plus the top-level stat (boot time) and
// self/auxv (clock tick rate) once per run. No other per-process file is
// opened: no command line and no env block (owner decision 2026-12-10).

// MaxProcesses is the upload's process limit (TS §3.4).
const MaxProcesses = 5000

const (
	maxCommChars = 16  // agent_process.comm VARCHAR(16)
	atClkTck     = 17  // AT_CLKTCK in the auxiliary vector
	defaultHZ    = 100 // #163 (b) fallback when auxv gives no tick rate
	kthreadd     = 2   // pid 2 and its children are kernel threads (#163 (g))
)

var errUnparsable = errors.New(reasonUnparsable)

// latestStart bounds started_at to what TIMESTAMPTZ and RFC 3339 can carry.
var latestStart = time.Date(9999, 12, 31, 23, 59, 59, 0, time.UTC).Unix()

// Process is one user-space process. The user name is resolved by the caller.
type Process struct {
	PID         int32
	PPID        int32
	UID         uint32 // real uid (#163 (c))
	Comm        string
	StartedAt   time.Time // UTC, whole seconds
	SystemdUnit *string
}

// ListProcesses walks the numeric entries of proc (the real call passes
// os.DirFS("/proc")) and returns every user-space process ordered by pid. A
// process that exits during the walk is skipped (#163 (f)); any other failure
// fails the whole source. Error texts carry no path or process data.
func ListProcesses(ctx context.Context, proc fs.FS) ([]Process, error) {
	btime, err := bootTime(proc)
	if err != nil {
		return nil, err
	}
	hz := clockTicks(proc)
	entries, err := fs.ReadDir(proc, ".")
	if err != nil {
		return nil, procErr("list", err)
	}
	out := make([]Process, 0, len(entries))
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("procs: %w", err)
		}
		pid, ok := pidOf(e.Name())
		if !ok {
			continue
		}
		p, gone, err := readProcess(proc, e.Name(), pid, btime, hz)
		if err != nil {
			return nil, err
		}
		if gone || p.PID == kthreadd || p.PPID == kthreadd {
			continue
		}
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b Process) int { return int(a.PID) - int(b.PID) })
	return out, nil
}

// SelectProcesses keeps the first limit processes of a pid-ordered list and
// reports whether any were dropped (TS §3.4, REQ-301).
func SelectProcesses(items []Process, limit int) ([]Process, bool) {
	if len(items) <= limit {
		return items, false
	}
	return items[:limit], true
}

// pidOf accepts a directory name made of ASCII digits only, as a positive pid.
func pidOf(name string) (int32, bool) {
	if name == "" || strings.TrimLeft(name, "0123456789") != "" {
		return 0, false
	}
	n, err := strconv.ParseInt(name, 10, 32)
	if err != nil || n <= 0 {
		return 0, false
	}
	return int32(n), true
}

// readProcess reads one pid. gone is true when the process exited meanwhile.
func readProcess(proc fs.FS, dir string, pid int32, btime, hz int64) (Process, bool, error) {
	var files [3][]byte
	for i, name := range [3]string{"stat", "status", "cgroup"} {
		data, err := readProcFile(proc, dir+"/"+name)
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ESRCH) {
			return Process{}, true, nil
		}
		if err != nil {
			return Process{}, false, procErr("read "+name, err)
		}
		files[i] = data
	}
	comm, ppid, start, err := parseStat(files[0])
	if err != nil {
		return Process{}, false, procErr("parse stat", err)
	}
	uid, err := parseRealUID(files[1])
	if err != nil {
		return Process{}, false, procErr("parse status", err)
	}
	secs := start / hz
	if btime < 0 || btime > latestStart || secs > latestStart-btime {
		return Process{}, false, procErr("parse stat", errUnparsable)
	}
	return Process{
		PID:         pid,
		PPID:        ppid,
		UID:         uid,
		Comm:        comm,
		StartedAt:   time.Unix(btime+secs, 0).UTC(),
		SystemdUnit: UnitFromCgroup(string(files[2])),
	}, false, nil
}

// parseStat returns comm (between the first "(" and the last ")"), ppid
// (field 4) and starttime in ticks (field 22).
func parseStat(data []byte) (string, int32, int64, error) {
	open, end := bytes.IndexByte(data, '('), bytes.LastIndexByte(data, ')')
	if open < 0 || end < open {
		return "", 0, 0, errUnparsable
	}
	rest := strings.Fields(string(data[end+1:])) // rest[0] is field 3
	if len(rest) < 20 {
		return "", 0, 0, errUnparsable
	}
	ppid, err := strconv.ParseInt(rest[1], 10, 32)
	if err != nil || ppid < 0 {
		return "", 0, 0, errUnparsable
	}
	start, err := strconv.ParseInt(rest[19], 10, 64)
	if err != nil || start < 0 {
		return "", 0, 0, errUnparsable
	}
	return cleanComm(data[open+1 : end]), int32(ppid), start, nil
}

// cleanComm turns each invalid byte into U+FFFD and keeps at most 16
// characters (#163 (a)).
func cleanComm(b []byte) string {
	var sb strings.Builder
	for n := 0; len(b) > 0 && n < maxCommChars; n++ {
		r, size := utf8.DecodeRune(b)
		sb.WriteRune(r) // RuneError (U+FFFD) for an invalid byte
		b = b[size:]
	}
	return sb.String()
}

// parseRealUID returns the first value of the "Uid:" line.
func parseRealUID(data []byte) (uint32, error) {
	for line := range strings.SplitSeq(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "Uid:"); ok {
			f := strings.Fields(v)
			if len(f) == 0 {
				return 0, errUnparsable
			}
			uid, err := strconv.ParseUint(f[0], 10, 32)
			if err != nil {
				return 0, errUnparsable
			}
			return uint32(uid), nil
		}
	}
	return 0, errUnparsable
}

// bootTime reads "btime" from the top-level stat file.
func bootTime(proc fs.FS) (int64, error) {
	data, err := readProcFile(proc, "stat")
	if err != nil {
		return 0, procErr("read boot time", err)
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		if v, ok := strings.CutPrefix(line, "btime "); ok {
			t, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
			if err != nil || t < 0 {
				break
			}
			return t, nil
		}
	}
	return 0, procErr("parse boot time", errUnparsable)
}

// clockTicks reads AT_CLKTCK from self/auxv (native-endian word pairs); any
// failure gives the fallback of 100 (#163 (b)).
func clockTicks(proc fs.FS) int64 {
	data, err := readProcFile(proc, "self/auxv")
	if err != nil {
		return defaultHZ
	}
	w := bits.UintSize / 8
	for i := 0; i+2*w <= len(data); i += 2 * w {
		key, val := auxWord(data[i:i+w]), auxWord(data[i+w:i+2*w])
		if key == 0 { // AT_NULL ends the vector
			break
		}
		if key == atClkTck && val > 0 && val <= math.MaxUint32 {
			return int64(val)
		}
	}
	return defaultHZ
}

func auxWord(b []byte) uint64 {
	if len(b) == 8 {
		return binary.NativeEndian.Uint64(b)
	}
	return uint64(binary.NativeEndian.Uint32(b))
}

// readProcFile reads one regular file of at most maxFileBytes. It checks the
// type before opening, so a FIFO in place of a proc file cannot block.
func readProcFile(proc fs.FS, name string) ([]byte, error) {
	fi, err := fs.Stat(proc, name)
	if err != nil {
		return nil, fmt.Errorf("stat: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return nil, errUnparsable
	}
	f, err := proc.Open(name)
	if err != nil {
		return nil, fmt.Errorf("open: %w", err)
	}
	defer func() { _ = f.Close() }()
	if fi, err = f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return nil, errUnparsable
	}
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if len(data) > maxFileBytes {
		return nil, errTooLarge
	}
	return data, nil
}

// procErr names the step and keeps the cause but drops the path a
// *fs.PathError would print (#163 (h): no paths or process data).
func procErr(step string, err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return fmt.Errorf("procs: %s: %w", step, err)
}
