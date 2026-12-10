# TASK-267 IMPL: agent wire types for the M12 inventory members and `server_version`

REQ-295, REQ-303 (agent side of REQ-294). TS §3.3 (L207), §6.5 (L1377, L1415–L1416); #162, #165. Two approvals (TS §8.2, agent).

## Files changed (only these)

- `agent/internal/agent/wire/wire.go`
- `agent/internal/agent/wire/decode.go`

No other file was touched. Diff: about +151 / −6 lines.

## What changed

### `wire.go`
- `HeartbeatResponse.ServerVersion *ServerVersion` with json `server_version`, wire `opt,max=32`. It is optional (absent from managers before 0.7.0) and, when present, must not be null. The new named type `ServerVersion` checks the #165 (a) pattern `^[0-9]+\.[0-9]+\.[0-9]+([.+~-][0-9A-Za-z.+~-]*)?$`, which is the same text as the `HeartbeatResponse.server_version` pattern in `manager/openapi.json` (TASK-265).
- The tri-state member type:
  - `type MemberState uint8` with `MemberAbsent` (the zero value, so decoding a missing key leaves it), `MemberFailed` and `MemberPresent`.
  - `type Member[T any] struct { State MemberState \`json:"-"\`; Truncated bool \`json:"truncated"\`; Items []T \`json:"items"\` }`.
  - `Member.MarshalJSON`: Failed → `null`; Present → `{"truncated":…,"items":[…]}` without HTML escaping; Absent → an error (an absent member is never encoded; `InventoryBody` leaves its key out).
  - `(*Member).UnmarshalJSON`: `null` → Failed; an object → Present.
- `InventoryBody` gets `ListenSockets Member[ListenSocketItem]` (`listen_sockets`, wire `opt,null,max=2000`) and `Processes Member[ProcessItem]` (`processes`, wire `opt,null,max=5000`). `InventoryBody.MarshalJSON` writes `os_info`, `packages` and `list_sha256` as before. It adds `listen_sockets` and then `processes` only when they are not Absent. With both Absent, the output bytes are exactly those of the 0.6.0 body (same struct order, no HTML escaping). Following the `Job` and `ResultsRequest` pattern, it uses variant structs, with no `omitempty`.
- `ListenSocketItem {protocol, address, port, uid, user_name, inode}` and `ProcessItem {pid, ppid, uid, user_name, comm, started_at, systemd_unit}`. All keys are required and nullable keys are pointers, as in #60. Their bounds match the TASK-265 schema and #162:
  - `port` 0–65,535; `uid` 0–4,294,967,295; `inode` 0–2^53−1 (lead decision 2026-12-10, superseding #162 (b); fixed after the tester's finding); `pid` and `ppid` 0–2^31−1.
  - `user_name` null or 1–64 code points; `comm` 1–16 code points; `systemd_unit` null or 1–255.
  - U+0000 is refused in every string (the default rule, which matches the schema's `^[^\x00]*$`).
  - `started_at` is the existing `Time` type: RFC 3339 with an offset, so a naive value is refused.
  - `SocketProtocol` accepts `tcp` and `udp` only.
  - `SocketAddress` checks the `ListenSocketItem.address` pattern copied verbatim from `manager/openapi.json`: IPv4 or IPv6, no prefix, no zone (#162 (d)). I chose the verbatim pattern over `netip.ParseAddr` so that Go and Python accept exactly the same set. `ipRe` does the same for `ip_addresses`.
- The package doc now describes the `opt` and `null` wire rules.

### `decode.go`
- New wire rule `null`, used only together with `opt`. In `checkShape`, an `opt` key whose value is `null` is now accepted when the field also has `null`. Without `null`, it is still refused, so `max_parallel_jobs` and `server_version` keep refusing `null`. A present, non-null member is shape-checked as the `Member` struct: `truncated` and `items` are required, no other key is allowed, and every item must have its exact keys.
- In `validate`, a value with the unexported `presence()` method (`Member`) is skipped when it is not Present. When it is Present, its item count is checked against the field's `max` (2,000 or 5,000), and then the normal walk runs. So a Present member with nil `Items` is refused ("must not be null").
- The heartbeat decoder still refuses every other unknown key, for example `"command"`, because the struct case's `used != len(obj)` check is unchanged.

## How to run (from `agent/`)

```
gofmt -l .                                  # prints nothing
go vet ./...                                # OK
CGO_ENABLED=0 go build ./...                # OK
go test ./internal/agent/wire/ ./internal/inventory/ ./internal/agent/...   # all pass (existing suites)
```

## Gate results (Linux, go1.27.2)

- `gofmt -l .`: printed nothing.
- `go vet ./...`: OK.
- `CGO_ENABLED=0 go build ./...`: OK. `GOOS=windows` build of `./internal/agent/wire/`: OK. A full `GOOS=windows go build ./...` fails in `internal/agent/cmaxclient` (undefined `unix.MemfdCreate` and others). That failure was there before this task and has nothing to do with it.
- `golangci-lint run ./...`: **NOT RUN**. Both installed binaries (`/usr/local/bin/golangci-lint`, built with go1.25, and `~/go/bin/golangci-lint` v2.14.0, built with go1.26) refuse to load the config because the module targets Go 1.27.2. The tester or CI needs a golangci-lint built with Go 1.27 or later.
- Existing wire contract suite (`contract_test.go`, including `TestContractNoOmitemptyAndExactKeys` and `TestContractFixtures` against the TASK-265 `openapi.json`): PASS. `internal/inventory` and `internal/agent/...` suites: PASS.
- To check my own work (not delivered as tests), I ran a throwaway test through `go test -overlay`. No file was added to the repository. It confirmed:
  - Both members missing, both null, one present, and both present all decode with the correct states and re-encode byte for byte.
  - These bodies are refused: a missing `truncated`, `items: null`, an extra key in a member or an item, an address with a zone, a string `port`, a naive `started_at`, and a missing `systemd_unit`.
  - 5,000 processes encode and 5,001 are refused. A Present member with nil items is refused.
  - On the heartbeat: no key, `"0.7.0"` and `"0.7.0.dev1+g1"` are accepted. `null`, `"banana"`, a value over 32 characters and `"command"` (with or without `server_version`) are refused.

## Notes for the tester and later tasks

1. **A `server_version` that does not match the pattern makes the whole heartbeat answer invalid.** This follows the #165 (a) contract pattern, which is also in the schema. For example, `"banana"` means the heartbeat answer fails to decode; it does not mean "the gate is closed and the answer is otherwise used". The #165 (b) "unparseable = closed" case is for TASK-277's comparison. It can still occur for values that match the pattern but whose numbers overflow an int. A REQ-303 (1) fake-manager row that sends `banana` therefore sees a failed heartbeat. The gate then stays as it was after the latest successful answer, which is closed after a fresh start. If the owner wants the answer kept and only the gate closed, this decoder must change, and that is a contract question for `main`.
2. **Duplicates are not checked in Go.** The Go `Validate` does not refuse duplicate `(protocol, address, port, inode)` or duplicate `pid` within one upload (#162 (f) is a manager decoder check, and the schema has no `uniqueItems`). TASK-268 and TASK-275 must therefore produce duplicate-free lists, or the manager answers 422. A netlink dump can repeat a socket while tables change during the dump.
3. `Member[T]` is not in the `TestContractNoOmitemptyAndExactKeys` pairs. `ListenSocketItem`, `ProcessItem`, `ListenSockets`, `Processes` and `Member` could be added to that test, keeping in mind that `Member` has the `State` field with `json:"-"`.
4. `ProcessItem.Comm` is bounded at 1–16 code points, per the column and REQ-296. TS §3.4 says the kernel gives at most 15 bytes. #163 (a) has the agent cut the name to 16 characters after U+FFFD replacement.
5. Frozen after W1 (plan §M12 notes): the names `Member`, `MemberState`, `MemberAbsent`, `MemberFailed`, `MemberPresent`, `ListenSocketItem`, `ProcessItem`, `SocketProtocol`, `SocketAddress`, `ServerVersion`, and the fields `InventoryBody.ListenSockets`, `InventoryBody.Processes` and `HeartbeatResponse.ServerVersion`.
