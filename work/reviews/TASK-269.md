# TASK-269 REVIEW: process collector over `fs.FS`

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-300 (1), (2), (4), REQ-301. Basis: TS §3.4 L242, L245, L247; TS §5.2 `agent_process`; #163 (a), (b), (c), (e), (f), (g), (h); #164. Agent change, so two approvals are needed (TS §8.2, PD-53). This is the first.

Verdict: APPROVED

## Scope reviewed

- Product files (new):
  - `agent/internal/inventory/procs.go` (276 lines);
  - `agent/internal/inventory/cgroupunit.go` (42 lines).

  These are exactly the task's files, and no other file changed.
- Tester file: `procs_test.go` (10 tests plus `FuzzProcFiles`).

## Re-run by the reviewer (from `agent/`, Go 1.27.2)

- `gofmt -l internal/inventory` printed nothing. `go vet ./internal/inventory/` is clean.
- `CGO_ENABLED=0 go build ./...` succeeds.
- `go test -count=1 ./internal/inventory/` reports ok.
- `go test -run '^$' -fuzz FuzzProcFiles -fuzztime 15s ./internal/inventory/`: PASS.
- `$(go env GOPATH)/bin/golangci-lint run ./internal/inventory/...`: 0 issues.
- `grep -rnw 'cmdline\|environ'` over the non-test `.go` files in `internal/inventory` and `internal/agent` finds nothing.

## Checks

**Only the allowed `/proc` files (REQ-300 (2), TS §3.4 L242, §8.1):**
- Every read goes through `readProcFile(proc, name)`. The names are:
  - `"stat"` and `"self/auxv"`, once per run;
  - `dir+"/"+{"stat","status","cgroup"}` per numeric entry, from a fixed array;
  - the one `fs.ReadDir(proc, ".")`.

  No name is built from data. No command line, environment or any other per-process file is opened.
- The tester's recording filesystem confirms this over the fixture and a 6,000-pid tree. The planted `cmdline` and `environ` reads go red. The canary files in the fixture never reach an item.
- The whole-word static check for REQ-300 (4) passes over `internal/inventory` and `internal/agent`.

**Field rules:**
- `comm` is the text between the first `(` and the last `)`. Each invalid byte becomes U+FFFD, and the result is cut to at most 16 characters without splitting a character (#163 (a)).
- ppid is field 4 and starttime is field 22, both counted after the last `)`.
- uid is the real (first) `Uid:` value (#163 (c)).
- `started_at` is `btime + starttime / AT_CLKTCK`, in UTC and whole seconds. The tick rate is auxv type 17, with a fallback of 100 (#163 (b)). Values past year 9999 fail the source.
- Kernel threads, meaning pid 2 and every process with ppid 2, are dropped without `PF_KTHREAD` (#163 (g)).
- The systemd unit (#164):
  - the v2 `0::` line wins, and `name=systemd` is used only when there is no v2 line;
  - the unit is the last segment ending in `.service` or `.scope`;
  - the result is null over 255 bytes. All five #164 examples are tested.
- Processes are ordered by pid. `SelectProcesses` keeps the first 5,000 and reports `truncated` (REQ-301, #163 (e)).

**Errors:**
- A vanished pid is skipped: an `ErrNotExist` or `ESRCH` on any of its three files (#163 (f)). Any other error fails the whole source, and `ListProcesses` returns nil items.
- `procErr` removes the `*fs.PathError` path. The texts are `procs: <step>: <cause>`, with no path, pid or name (#163 (h)), and `errors.Is` still works through `%w`.
- `ctx` is checked before each pid, and cancellation returns a wrapped `ctx.Err()`.
- `readProcFile` checks that the file is regular before and after `Open`, so a FIFO cannot block (builder checklist 14). Reads are capped at 1 MiB.

**Security invariants:**
- No exec, socket, write or logging, and nothing outside `/proc`.
- It runs in `bitscan-agent` with no privilege (TS §3.4 L245, REQ-304).
- On a host with `hidepid`, the list simply shrinks; that is not an error.

**Scope:** 318 lines including comments, about 200 code lines, against a 190 estimate (nit 3). No unrelated changes, and every helper is used.

**Tests:**
- 28 cases, including:
  - 14 `comm` edge cases;
  - 5 auxv fallback shapes;
  - 9 vanish combinations, and 18 errors or malformed shapes that fail the source;
  - 22 cgroup inputs;
  - the 5,000/5,001 boundary.
- One test runs on the real `/proc`.
- The 60 s fuzz target checks invariants, not only absence of panics.
- 12 plants are red. These include `cmdline` and `environ` reads, kernel threads kept, last-5,000 truncation, first-`)` comm, effective uid, first unit segment, a vanished pid failing the source, auxv ignored, and the error path kept.

## Open question (not a defect of this task)

An unprivileged process can set an empty `comm` (`prctl(PR_SET_NAME, "")`). `ListProcesses` then returns `Comm: ""`, while the contract requires 1–16 characters (TASK-265 and TASK-267). Left unhandled in TASK-275, any local user could make the processes member, or the whole upload, fail. That would touch G2 (mandatory inventory).

Returning the raw value here is correct: the collector reports what the kernel shows. The lead has asked the owner for a decision (placeholder, drop the process, or failed source). TASK-275 must not be approved until it applies that recorded decision.

## Findings

1. **nit:** `procs.go` `SelectProcesses` panics on a negative `limit`, while the socket `Select` clamps it to 0. The only caller passes `MaxProcesses`, so this is harmless. Clamp it for symmetry when the file is next touched.
2. **nit:** `cgroupunit.go` treats a segment that is exactly `.service` or `.scope` as a unit. A real cgroup tree never has one, and the manager accepts it (1–255 characters). No change.
3. **nit:** the files total 318 lines against a 190 estimate. About 200 are code lines and the rest are spec-citing comments. Acceptable for two files.

No blocking or should-fix findings. The second approval (PD-53) is still to come.
