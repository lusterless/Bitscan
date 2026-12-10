# TASK-267 TEST: agent wire types for the M12 members and `server_version`

**Verdict: PASS**

REQ-295, REQ-303 (agent side of REQ-294). TS §3.3 L207, §6.5 L1377, L1415–L1416; #162, #165; lead decisions 2026-12-10 (inode 0..2^53−1; a `server_version` that breaks the pattern makes the whole answer invalid). Rigor: **full** (agent). Impl report: `work/reports/TASK-267-impl.md`.

## Test files

- New: `agent/internal/agent/wire/members_test.go`. It has 8 tests and 26 cases including subtests.
- New goldens: `agent/internal/agent/wire/testdata/inventory_v060_multi_arch.json` and `inventory_v060_raw_emoji_and_escapes.json`.
  - They were made by the 0.6.0 wire package (`git show HEAD:agent/internal/agent/wire/{wire,decode}.go`, built in a scratch module; there are no local tags) from the shared fixtures `request_valid_multi_arch.json` and `request_valid_raw_emoji_and_escapes.json`.
  - They are the oracle for "both members absent gives the 0.6.0 bytes".
- Changed: `agent/internal/agent/wire/contract_test.go`.
  - `TestContractNoOmitemptyAndExactKeys` now also pairs `ListenSocketItem` and `ProcessItem` with their OpenAPI components (CHK-M12-230 "exactly the TS §6.5 keys").
  - `manifestEntries = 346`, from the TASK-265 TEST.

## Commands and counts (Linux, Go 1.27.2)

| Run | Command (from `agent/`) | Result |
| --- | --- | --- |
| G30 re-run after the inode fix | `go test -count=1 -run 'TestContractFixtures/inventory/request_invalid_inode_2_53' ./internal/agent/wire/` | 1/1 passed |
| New tests | `go test -count=1 -run 'TestMembers\|TestMemberStates\|TestPresentNil\|TestMemberFixtures\|TestPresentFixture\|TestHeartbeatServerVersion\|TestEncodeRefuses\|TestItemTypes' ./internal/agent/wire/` | 26/26 passed, 0 failed, 0 errors, 0 skipped |
| Wire package | `go test -count=1 ./internal/agent/wire/` | 458/463 passed, 0 failed, 5 skipped |
| Affected (every package importing `wire`, 12 packages) | `go test -count=1 <cmaxclient enrol loops runnerclient state token transport wire inventory runner runner/proto spool>` | 1238/1245 passed, 0 failed, 7 skipped |
| Format | `gofmt -l internal/agent/wire` | prints nothing |
| Vet | `go vet ./internal/agent/wire/` | clean |
| Lint | `$(go env GOPATH)/bin/golangci-lint run ./internal/agent/wire/...`, binary v2.14.0 built with go1.27.2 (the `/usr/local/bin` copy refuses this module) | 0 issues |

What the skips are:
- 5 wire skips: `schema_gap` lone-surrogate fixtures. Go decodes `\ud800` as U+FFFD, so per decisions 2026-10-23 and 2026-10-24 the Go test asserts nothing for them. One of the five, `request_invalid_comm_lone_surrogate`, is new in M12 and follows the same convention.
- 2 more skips in the affected run, both pre-existing. They are permission-denied cases that cannot fail under root in this sandbox: `TestWatchPermissionDeniedReturnsError` in inventory and `TestCorruptSeenFileRefusesStart/unreadable_(non-root)` in loops.

## Mutation plants

Each plant ran in a throwaway copy under the scratchpad (`plant267/`, with `manager/tests/contract` and `manager/openapi.json` copied too). The clean copy was green first, as a control.

| Plant | Change | Result |
| --- | --- | --- |
| CHK-M12-392 | Absent member written as `null` (both keys always sent) | red: 5 tests (`TestContractFixtures`, `TestMembersAbsentBodyIsThe060Body`, `TestMemberStatesEncode`, `TestPresentNilItemsAndAbsentMarshalRefused`, `TestMemberFixturesDecodeToTheirStates`) |
| CHK-M12-393 | Unknown-key check skipped for `HeartbeatResponse` | red: 3 contract fixtures (`extra_key_jobs`, `extra_key_command`, `extra_key_processes`) and 2 `TestHeartbeatServerVersion` cases. My first attempt keyed on a root path of `"$"`; the real root is `"body"`, so it changed nothing and "survived". After re-planting on the type, it is red. |
| extra: pattern removed | `ServerVersion.check()` returns nil | red: 4 contract fixtures and 4 `TestHeartbeatServerVersion` cases (banana, two parts, `v` prefix, empty) |
| extra: forbidden field | `Cmdline string \`json:"cmdline"\`` added to `ProcessItem` | red: 6 tests, including `TestContractNoOmitemptyAndExactKeys` and `TestItemTypesHaveNoForbiddenFields` |
| G30 inode | `wire.go` inode max set back to 2^63−1 (the original defect) | red before the fix: `request_invalid_inode_2_53` accepted. The new `TestEncodeRefusesOutOfContractItems` "socket inode 2^53" case also covers it. |

## Acceptance coverage

- **CHK-M12-230.** Every member fixture decodes to its expected states and re-encodes to an equal JSON value. The bound values survive: inode 2^53−1, uid 2^32−1, pid 2^31−1, port 0, null names, a multibyte `comm`, and the `started_at` offset. The item structs carry exactly the OpenAPI keys.
- **CHK-M12-231.**
  - Absent sends no key, Failed sends `null`, and Present sends `{"truncated":…,"items":[…]}`, with `[]` when empty.
  - A Failed member never leaks leftover items.
  - The keys come after `list_sha256`.
  - With both members Absent, the body is byte-identical to the 0.6.0 goldens.
  - A Present member with nil items, or a direct Marshal of an Absent member, is refused.
- **CHK-M12-232.**
  - Accepted: an answer with no key (gives nil), `0.7.0`, `0.7.0-1+b2~x.y`, and a 32-character value.
  - Refused: 33 characters, null, `banana` (the whole answer, per the lead decision), `0.7`, `v0.7.0`, an empty string, a number, `command`, and `processes`.
- **CHK-M12-233.** In a scratch build, the 0.6.0 decoder refuses the `server_version` heartbeat fixture ("unknown key") and accepts the defaults fixture. It also refuses an inventory body with members. This was recorded in the TASK-265 TEST, and the same scratch module produced the goldens.
- **CHK-M12-234.** `Encode` refuses each of these (22 cases):
  - socket: inode 2^53 and −1, port 65,536 and −1, uid 2^32, protocol `sctp`, an address with a zone, a prefix or a hostname, a `user_name` of 65 characters, empty, or containing NUL;
  - process: pid 2^31, ppid −1, `comm` empty, 17 characters or containing NUL, `systemd_unit` 256 characters or empty;
  - caps: 2,001 sockets and 5,001 processes.

  The maximal values pass, and so do exactly 2,000 sockets with 5,000 processes.

## Rows for `tests/m12/report.md`

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-230 | `go test -count=1 ./internal/agent/wire/` | PASS | `TestMemberFixturesDecodeToTheirStates`, `TestPresentFixtureValues`, exact-keys pairs for both item types |
| CHK-M12-231 | same | PASS | `TestMemberStatesEncode` (5 cases); `TestMembersAbsentBodyIsThe060Body` byte-equal to 2 goldens made by 0.6.0 |
| CHK-M12-232 | same | PASS | `TestHeartbeatServerVersion` 13/13; `banana` refuses the whole answer |
| CHK-M12-233 | 0.6.0 scratch module (HEAD wire.go and decode.go) | PASS | 0.6.0 decoder refuses `server_version` and the members ("unknown key"), accepts the defaults |
| CHK-M12-234 | same | PASS | `TestEncodeRefusesOutOfContractItems`: 22 out-of-bound values refused, maxima and caps accepted |
| G30 (Go half) | single re-run of `request_invalid_inode_2_53` | PASS | 1/1 after the TASK-267 inode fix (FAIL before) |
| CHK-M12-392 | plant: Absent written as null | red | 5 tests failed |
| CHK-M12-393 | plant: heartbeat unknown keys allowed | red | 3 fixtures and 2 cases failed |
| lint | gofmt, vet, golangci-lint v2.14.0 (GOPATH binary) | PASS | no output, clean, 0 issues |
| affected | 12 packages importing `wire` | PASS | 1238/1245 passed, 0 failed, 7 skipped (5 lone-surrogate `schema_gap`, 2 root-only permission cases) |
