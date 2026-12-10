# TASK-267 REVIEW: agent wire types for the M12 inventory members and `server_version`

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-295, REQ-303 (3), the agent side of REQ-294 (2). Sources: TS §3.3 L207, §6.5 L1377, L1415–L1416; #162, #165; lead decisions of 2026-12-10 (inode 0..2^53−1; a `server_version` that breaks the pattern refuses the whole answer; Go does not check duplicates). Agent change, so two approvals are needed (TS §8.2, PD-53). This is the first.

Verdict: APPROVED

## Scope reviewed

- `agent/internal/agent/wire/wire.go` and `agent/internal/agent/wire/decode.go`: about +151/−6 lines, which are exactly the two files in the task.
- Tester changes:
  - new `members_test.go`;
  - two 0.6.0 goldens under `testdata/`;
  - `contract_test.go`, which sets the manifest count to 346 and adds two exact-keys pairs.

## Re-run by the reviewer (from `agent/`, Go 1.27.2)

- `gofmt -l .` prints nothing. `go vet ./internal/agent/wire/` is clean.
- `CGO_ENABLED=0 go build ./...` succeeds. `go mod verify` reports all modules verified.
- `$(go env GOPATH)/bin/golangci-lint run ./...` reports 0 issues.
- `go test -count=1 ./internal/agent/wire/` passes. `-v` shows exactly 5 skips, all `schema_gap` lone-surrogate fixtures:
  - `enrol/…hostname`, `heartbeat/…last_error`;
  - `inventory/…package_name`, `inventory/…raw_deep_key`;
  - the new `inventory/request_invalid_comm_lone_surrogate`.

  These are justified by the lead rulings of 2026-10-23 (`work/decisions.md` L95). `encoding/json` turns `\ud800` into U+FFFD, so Go cannot see the surrogate. The fixture is model-only and is enforced by the manager.

## Checks

**Spec and contract conformance:**

- **`HeartbeatResponse.ServerVersion`:**
  - It is `*ServerVersion` with `opt,max=32`, so it may be absent and is never null.
  - It is checked against the #165 (a) pattern, which is the same text as the TASK-265 schema.
  - Go `regexp` is RE2.
  - Per the lead decision, a value that breaks the pattern refuses the whole answer. The "unparseable = closed" case stays with TASK-277.
- **Three-state member:**
  - `Member[T]` has the zero value `MemberAbsent`, so a missing key leaves it absent.
  - `null` decodes to `MemberFailed`, and an object decodes to `MemberPresent`.
  - For encoding: Failed gives `null`, Present gives `{"truncated","items"}`, and Absent returns an error. That error is never reached through `InventoryBody`, which leaves the key out.
  - A Failed member never encodes leftover items.
- **`InventoryBody.MarshalJSON`:**
  - It uses variant structs in the established `Job`/`ResultsRequest` pattern, with no `omitempty`.
  - The members follow `list_sha256` in TS §6.5 order.
  - With both members absent, the body is the 0.6.0 body byte for byte. `TestMembersAbsentBodyIsThe060Body` checks this against two goldens that the HEAD (0.6.0) wire package produced, including the raw/emoji/escape fixture, so HTML escaping is also covered.
- **Item types:**
  - Exactly the TS §6.5 keys, with nullable keys as required pointers (#60 rule). The exact-keys test now pairs both items with their OpenAPI components.
  - Bounds match TASK-265 and #162:
    - `port` 0–65,535, `uid` 0–2^32−1, `inode` 0–2^53−1, `pid`/`ppid` 0–2^31−1;
    - `user_name` 1–64, `comm` 1–16, `systemd_unit` 1–255 code points;
    - U+0000 refused, and `started_at` with an offset.
  - The socket address pattern is copied verbatim from `openapi.json` (no prefix, no zone).
  - `ProcessItem` has no command-line, environment or owning-process field. `TestItemTypesHaveNoForbiddenFields` and the tester's `cmdline` plant both check this.

**Decoder:**
- The new `null` rule is honoured only together with `opt`. `max_parallel_jobs` and `server_version` still refuse null.
- A present member is shape-checked as a closed struct: `truncated` and `items` are required, and every item must have exactly its keys.
- `validate` skips a non-present member. It bounds a present one at 2,000 or 5,000 items and refuses nil `items`.
- The struct-level `used != len(obj)` check is unchanged, so `"command"`, `"jobs"` and `"processes"` are still refused on the heartbeat. Plant CHK-M12-393 is red.

**Security invariants:**
- No listener, push channel or command path.
- No field that could carry `cmdline` or `environ` (TS §3.4, §8.1).
- Nothing logged.
- Pinning and TLS are untouched.

**Scope:** 2 files, within the ~120 estimate plus doc lines. No unrelated refactor. The `rule.null` field and the `presence()` hook are used by this task.

**Tests:**
- 26 new cases, covering CHK-M12-230 to -234:
  - fixtures decode to their states and round-trip;
  - 22 out-of-bound `Encode` refusals, with the maxima accepted;
  - 13 heartbeat cases.
- The plants were red: Absent written as null, heartbeat unknown keys allowed, pattern removed, a `cmdline` field added, and the inode bound put back to 2^63−1.
- The affected packages pass (1238/1245; 7 skips: the 5 above and 2 pre-existing root-only permission cases).

## Findings

1. **nit:** `contract_test.go` (`TestContractNoOmitemptyAndExactKeys`) pairs the item types but not the member components `ListenSockets` and `Processes`. These are `Member[T]` with a `json:"-"` `State`. Their key set is enforced at runtime by `checkShape` and by the fixtures (`truncated` missing, extra member key), so this is coverage polish only. It could be added in TASK-275's TEST.
2. **nit (carry to TASK-268/275):** the Go side does not refuse duplicate socket keys or pids (lead decision 2026-12-10). The collectors must de-duplicate before encoding, or the manager answers 422. That is already recorded in `work/decisions.md` and in the TASK-268 `Select` interface. Nothing to do here.

No blocking or should-fix findings. The second approval (PD-53) is still to come.
