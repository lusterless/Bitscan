# TASK-269 TEST: process collector over `fs.FS`

**Verdict: PASS.** One open spec question is raised to `main` (empty `comm`, below). It does not block this task's acceptance criteria, but TASK-275 depends on its answer.

REQ-300, REQ-301. TS §3.4 L241–L242, L247; agreed answers #163 (a), (b), (c), (e), (f), (g), (h) and #164 (`work/open-questions.md`, 2026-12-10). Rigor: **full** (agent). Impl report: `work/reports/TASK-269-impl.md`. API under test: `ListProcesses(ctx, fs.FS)`, `SelectProcesses(items, limit)`, `UnitFromCgroup(string) *string`, `MaxProcesses = 5000`.

## Test file (new)

`agent/internal/inventory/procs_test.go` has 10 tests plus `FuzzProcFiles`, 28 cases including subtests.
- The `/proc` formats are written from proc(5): a 52-field `stat`, a `status` with `Uid:`, auxv word pairs, and the top-level `stat` with `btime`.
- The fixture tree also holds `<pid>/cmdline`, `<pid>/environ` and `self/cmdline`, each carrying a `SECRET-CANARY`. The recording filesystem proves they are never opened, and no canary reaches an item.

## Commands and counts (from `agent/`, Linux, Go 1.27.2)

| Run | Command | Result |
| --- | --- | --- |
| New tests, first run | `go test -count=1 -run '<10 test names>\|FuzzProcFiles' ./internal/inventory/` | 26/28 passed, 2 failed, 0 skipped. Both were **test bugs**: (1) my no-process-data check rejected the `/` in the errno text "input/output error"; (2) the cancel bound counted the rest of the current pid's files, and without a `StatFS`, `fs.Stat` costs an extra Open. Fixed: the check now looks for the path or pid, and the rule is "no other pid's file after the cancel". |
| Re-run of the 2 failing tests | `go test -count=1 -run 'TestVanishedAndFailedPids\|TestTruncationAndCancel' ./internal/inventory/` | 2/2 passed |
| New tests | same filter as the first run | 28/28 passed, 0 failed, 0 errors, 0 skipped |
| Stability | `-count=3` on the walk, truncation and recorder tests | ok |
| Fuzz (CHK-M12-087) | `go test -run '^$' -fuzz FuzzProcFiles -fuzztime 60s ./internal/inventory/` | PASS: 838,702 execs, 40 interesting inputs, no failure |
| Affected | `go test -count=1 ./internal/inventory/`. The collector has no caller yet; TASK-275 adds one. | 168/169 passed, 0 failed, 1 skipped (`TestWatchPermissionDeniedReturnsError`, root-only, pre-existing) |
| Format, vet | `gofmt -l internal/inventory`; `go vet ./internal/inventory/` | nothing printed; clean |
| Lint | `$(go env GOPATH)/bin/golangci-lint run ./internal/inventory/...` (v2.14.0, go1.27.2) | 0 issues, after fixing one staticcheck QF1001 nit in my test. No product finding. |

## Mutation plants

Each plant ran in a scratch copy (`scratchpad/plant269/`), after a green control run.
- The cmdline and environ plants build the file name by concatenation (`"cmd"+"line"`), so that they test the recording filesystem and not the static word check.

| Plant | Change | Result |
| --- | --- | --- |
| CHK-M12-320 | collector also opens `<pid>/cmdline` | red: `TestOnlyAllowedProcPathsAreOpened` |
| CHK-M12-321 | `environ` read, first value put in `comm` | red: fixture, comm, recorder tests |
| CHK-M12-322 | kernel threads not excluded | red: fixture, vanished, truncation tests |
| CHK-M12-323 | truncation keeps the last 5,000 | red: `TestTruncationAndCancel` |
| CHK-M12-384 | `comm` up to the first `)` | red: 4 tests |
| CHK-M12-385 | effective (second) uid | red: fixture, `TestRealUID` |
| CHK-M12-386 | pid 2 only, children kept | red: 3 tests |
| CHK-M12-387 | first `.service`/`.scope` segment | red: fixture, `TestUnitFromCgroup` |
| CHK-M12-388 | vanished pid fails the source | red: `TestVanishedAndFailedPids` |
| extra | `AT_CLKTCK` ignored (always 100) | red: `TestStartedAtTickRate` and the recorder (auxv never read) |
| extra | `*fs.PathError` path kept in the error text (#163 (h)) | red: `TestVanishedAndFailedPids` |
| extra | a v1 `name=systemd` line overrides the v2 line | red: `TestUnitFromCgroup`. A first variant (`break` → `continue`) is an equivalent mutant because `!ok` still guards the override, so I replaced it. |

## Acceptance coverage

- **CHK-M12-258.** On the fixture tree (pids 1, 2, 3 and 57 with ppid 2, 400, 401, 9000), the exact items come back in pid order. Pid 2 and its children are excluded; pid 1 is kept with ppid 0. Each item's ppid, uid, comm, `started_at` and unit are correct. Non-numeric entries (`self`, `sys`, `meminfo`) are skipped. `ReadDir` returns names in lexical order (`400` < `57` < `9000`), so this also proves the numeric sort.
- **CHK-M12-259.** 14 `comm` cases:
  - `a) (b`, `x (y) z`, double spaces, `)`, `end)`, `(`, 15 bytes, and digits inside `comm`; in every case ppid and starttime are still read after the last `)`;
  - invalid bytes and a cut multibyte character become U+FFFD;
  - 17 × `é` gives 16, 16 ASCII plus `é` gives 16, and a 16-character CJK name is kept.
  - The result is always valid UTF-8 and at most 16 characters.
- **CHK-M12-260.** `Uid: 1000 0 0 0` gives 1000; `0 1000 …` gives 0; uint32 max is kept. A missing value, a non-number, 2^32 and −1 fail the source.
- **CHK-M12-261.** `started_at` is `btime + starttime ÷ tick`, in UTC, whole seconds, with an RFC 3339 `Z`, at both 100 and 250 Hz.
  - The tick falls back to 100 when there is no type 17, when 17 comes after `AT_NULL`, when the value is 0, when auxv is missing, or when it is cut short.
  - A missing, non-numeric or negative `btime` fails the source.
  - A year past 9999 fails the source.
- **CHK-M12-262.**
  - Skipped, rest kept: `ErrNotExist`, `ENOENT` or `ESRCH` on any of the three files.
  - Whole source fails: `EACCES`, `EIO` or `ErrPermission`, with the cause kept for `errors.Is`. So do 5 malformed `stat` shapes, a `status` without `Uid:`, a FIFO in place of `stat`, a `status` of 1 MiB + 1, a missing top-level `stat`, and an unreadable `/proc`.
  - Every error text is `procs: <step>: <cause>`, with no pid, path or comm.
- **CHK-M12-263.** Over the fixture and a 6,000-pid tree, every Open, Stat, ReadDir and ReadFile path lies within `.`, `stat`, `self/auxv` and `<pid>/{stat,status,cgroup}`. The recorder is shown to see the calls, and a planted `400/cmdline` or `self/environ` read through it is reported.
- **CHK-M12-264.** Each tree also has 300 kernel threads, which are never counted.
  - 5,000 user processes: all kept, `false`. 5,001: the first 5,000 by pid, `true`.
  - Cancelling before the walk returns a wrapped `context.Canceled` with nil items. Cancelling during it does the same, and no other pid's file is opened afterwards.
- **CHK-M12-265.** 22 inputs:
  - all five #164 examples;
  - `0::/`, empty and garbage input give null; so do `foo.service.d` (alone or with a sub-path), a bare `.slice`, and v1 controllers without `name=systemd`;
  - a 255-byte unit is kept and a 256-byte unit gives null;
  - v1-only input uses `name=systemd`; with mixed v1 and v2, the v2 line wins in either order;
  - a nested containerd `.scope` and a missing trailing newline are handled.
- **CHK-M12-266 (APP).** On this host's real `/proc` through `os.DirFS("/proc")`:
  - pid 1 and the test's own pid are present, with this process's `comm` and uid;
  - no item has pid 2 or ppid 2;
  - every `started_at` is after 2000 and no later than now;
  - the list is in pid order.
- **CHK-M12-087.** The 60 s fuzz feeds random `stat`, `status` and `cgroup` contents. It checks: no panic; an error never comes with items; every item has the right pid, ppid not 2 and not negative, `comm` as valid UTF-8 of at most 16 characters, and `started_at` in UTC up to year 9999; any unit is at most 255 bytes, contains no `/`, and ends in `.service` or `.scope`.
- **CHK-M12-277 (run early, static).** No non-test `.go` file under `internal/inventory` or `internal/agent` contains the whole word `cmdline` or `environ` (PASS; 2 roots scanned). The pattern itself is shown to match `cmdline` and not "environment".

## Open spec question (sent to `main`): an empty `comm`

On this host, `prctl(PR_SET_NAME, "")` succeeds for any unprivileged process, and `/proc/<pid>/stat` then shows `()`. I checked this with a one-line ctypes call. `ListProcesses` returns `Comm: ""` for such a process. The wire contract (TASK-265 and TASK-267: `comm` 1–16) and the manager both refuse an empty `comm`. In my TASK-267 tests, `wire.Encode` refuses "process comm empty".

So unless TASK-275 handles this case, any local user can make the processes member fail, or the whole inventory upload fail. That would touch G2, the mandatory inventory. #163 (a) covers invalid bytes and length, not emptiness. The options are: substitute a placeholder, drop the process, or treat the member as a failed source. That is a decision for the owner, so this report asserts nothing about empty `comm`.

## Rows for `tests/m12/report.md`

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-258 | `go test -count=1 -run TestListProcessesFixture ./internal/inventory/` | PASS | exact items for pids 1, 400, 401, 9000; pid 2, 3 and 57 excluded; numeric order |
| CHK-M12-259 | `-run TestCommEdgeCases` | PASS | 14 cases; ppid and starttime read after the last `)`; U+FFFD; ≤ 16 characters |
| CHK-M12-260 | `-run TestRealUID` | PASS | real uid; 4 good and 4 bad values |
| CHK-M12-261 | `-run TestStartedAtTickRate` | PASS | 100 and 250 Hz; 5 fallback shapes; bad `btime` and year > 9999 fail the source |
| CHK-M12-262 | `-run TestVanishedAndFailedPids` | PASS | 9 vanish combinations skipped; 9 errors plus 9 malformed shapes fail the source; error texts carry no data |
| CHK-M12-263 | `-run TestOnlyAllowedProcPathsAreOpened` | PASS | fixture and 6,000 pids within the allowed set; planted cmdline and environ reads reported |
| CHK-M12-264 | `-run TestTruncationAndCancel` | PASS | 5,000/false, 5,001/true first by pid; cancel before and during the walk |
| CHK-M12-265 | `-run TestUnitFromCgroup` | PASS | 22 inputs including every #164 example, 255/256 bytes, v1 and mixed |
| CHK-M12-266 | `-run TestListProcessesRealProc` | PASS | real `/proc`: pid 1, own pid, comm and uid; no kernel threads |
| CHK-M12-087 | `go test -run '^$' -fuzz FuzzProcFiles -fuzztime 60s ./internal/inventory/` | PASS | 838,702 execs, no failure |
| CHK-M12-277 | `-run TestNoCmdlineOrEnvironInSources` | PASS | whole-word scan of `internal/inventory` and `internal/agent` |
| CHK-M12-320..323 | plants | red | see the plant table |
| CHK-M12-384..388 | plants | red | see the plant table |
| lint | gofmt, vet, golangci-lint v2.14.0 (GOPATH binary) | PASS | 0 issues |
| affected | `go test -count=1 ./internal/inventory/` | PASS | 168/169 passed, 0 failed, 1 skipped (root-only watch test) |
