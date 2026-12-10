# TASK-269 IMPL: process collector over `fs.FS`

REQ-300, REQ-301. Spec: TS §3.4 (Processes row, upload limits), TS §5.2 `agent_process`; answers #163 (a), (b), (c), (e), (f), (g), (h) and #164; plan D2 (`work/plans/M12-breakdown.md`).

## Files (new, both in the task's list; nothing else touched)

- `agent/internal/inventory/procs.go` (276 lines including comments)
- `agent/internal/inventory/cgroupunit.go` (42 lines)

## API (frozen after W1)

```go
const MaxProcesses = 5000
type Process struct { PID, PPID int32; UID uint32; Comm string; StartedAt time.Time; SystemdUnit *string }
func ListProcesses(ctx context.Context, proc fs.FS) ([]Process, error)   // all user-space processes, sorted by pid
func SelectProcesses(items []Process, limit int) ([]Process, bool)       // first `limit`, truncated flag
func UnitFromCgroup(content string) *string
```

`ListProcesses` does not truncate: TASK-275 calls `SelectProcesses(list, MaxProcesses)`. `user_name` is not resolved here (TASK-275, `/etc/passwd`).

## Behaviour

- Paths opened through `proc` (and only these): the directory read of `.`, `stat`, `self/auxv`, and for each numeric entry `<pid>/stat`, `<pid>/status`, `<pid>/cgroup`. Each file is first checked with `fs.Stat` (must be regular, so a FIFO fails at once, builder checklist 14), then `Open`, then `f.Stat` again, and read up to 1 MiB (`maxFileBytes`; over that the source fails with `errTooLarge`). A recording filesystem therefore sees a `Stat` (or, for an `fs.FS` without `StatFS`, an extra `Open`) of the same path before every read.
- Numeric entry: ASCII digits only, parsed as a positive int32; other names are skipped.
- `stat`: `comm` is between the first `(` and the last `)`; field 4 ppid, field 22 starttime. `comm` turns each invalid UTF-8 byte into U+FFFD and keeps at most 16 characters (#163 (a)).
- `status`: the first value of `Uid:` (real uid, #163 (c)).
- `started_at = btime + starttime / AT_CLKTCK` (integer seconds), UTC. `btime` from `stat`; tick rate is auxv key 17 (native-endian word pairs, stops at `AT_NULL`), fallback 100 if auxv is unreadable or has no usable value (#163 (b)). A value past 9999-12-31 fails the source as unparsable.
- Kernel threads: pid 2 and every process with ppid 2 are dropped; `PF_KTHREAD` is not used (#163 (g)).
- Vanished pid: an `fs.ErrNotExist` or `ESRCH` on any of its three files skips that pid (#163 (f)).
- Any other read or parse error, or a missing/bad `btime`, fails the whole source (returns an error; TASK-275 turns it into `null` plus `raw.errors.processes`). Error texts are `procs: <step>: <cause>`; the `*fs.PathError` path is removed, so no path, pid or process name is in the text (#163 (h)).
- `ctx` is checked before each pid; cancellation returns a wrapped `ctx.Err()`.
- `UnitFromCgroup`: uses the `0::` line, or the `name=systemd` line when there is no `0::` line; returns the last path segment ending in `.service` or `.scope`; nil when none matches or that segment is over 255 bytes (#164).
- Neither file contains the strings forbidden by REQ-300 (4) (checked with grep, including comments).

## Gates (run from `agent/`, Linux, go1.27.2)

- `gofmt -l .`: empty
- `go vet ./...`: OK
- `CGO_ENABLED=0 go build ./...`: OK
- `golangci-lint run ./...` (v2.14.0, built with go1.27.2 into GOPATH/bin because the one in `/usr/local/bin` is built with go1.25 and refuses the go 1.27.2 module): 0 issues (whole module, including the parallel TASK-267/268 files as they stood)
- `go mod verify`: all modules verified
- Manual sanity (throwaway copy in the scratchpad, deleted): on this host's `/proc` the output matched `ps -eo pid,ppid,uid,comm,lstart` for user-space processes, with kernel threads absent; the #164 examples gave the expected units.

## Notes for the tester

- Not part of this task but seen by the REQ-300 (4) grep: `agent/internal/inventory/command.go:54` has the word "environment" in a comment (pre-existing, from M4). It contains the substring `environ`, so a plain substring check over `internal/inventory` will be red until that comment changes or the check matches whole words. I did not edit it (outside my task's files); reported to the tester and main.
- `comm` with U+0000 cannot come from the kernel; it is passed through unchanged.
- LOC: 318 lines total across both files including comments (estimate 190); code lines are about 200.
