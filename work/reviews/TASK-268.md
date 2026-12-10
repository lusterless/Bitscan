# TASK-268 REVIEW: `sock_diag` codec (pure)

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-299 (1), REQ-301. TS §3.4 L241, L247; #162 (d), (f), (g); #163 (e). Interface as approved by the lead (decisions 2026-12-10: `BuildRequests() []Dump`, `ParseReplies(b, d Dump)`, `Select` with dedupe before the cut). Agent change: two approvals (TS §8.2, PD-53); this is the first.

Verdict: APPROVED

## Scope reviewed

- `agent/internal/inventory/sockdiag.go`: new, 237 lines. It is the only product file. The transport is TASK-274.
- Tester files:
  - `sockdiag_test.go` (8 tests and `FuzzParseReplies`);
  - `testdata/sockdiag/*.bin` (6 datagrams recorded from the 6.18 kernel).

## Re-run by the reviewer (from `agent/`, Go 1.27.2)

- `gofmt -l internal/inventory` printed nothing. `go vet ./internal/inventory/` is clean.
- `GOOS=windows CGO_ENABLED=0 go build ./internal/inventory/` succeeds, so the file has no platform calls.
- `go test -count=1 ./internal/inventory/` reports ok.
- `go test -run '^$' -fuzz FuzzParseReplies -fuzztime 15s ./internal/inventory/`: PASS, with no failure.
- `$(go env GOPATH)/bin/golangci-lint run ./internal/inventory/...`: 0 issues.

## Checks

**Spec conformance (TS §3.4 L241, L247):**
- **Requests:** four `SOCK_DIAG_BY_FAMILY` dumps, TCP and UDP, each over AF_INET and AF_INET6. TCP asks for state mask `1<<TCP_LISTEN`. UDP asks for `1<<TCP_CLOSE`, which is how the kernel reports an unconnected UDP socket and what `ss` shows as UNCONN.
- **Filter:** the parser filters again. TCP is kept only in LISTEN, and UDP only in CLOSE with a port other than 0 ("bound to a port"; #162 (g)).
- **Fields collected:** protocol, address, port, uid and inode only. The owning process is not collected.
- **Struct layout:** I checked the offsets against the kernel structs.
  - `inet_diag_req_v2` is 56 bytes.
  - `inet_diag_msg` is 72 bytes: `id.sport` at 4 (big-endian), `src` at 8, `uid` at 64 and `inode` at 68 (native byte order).
  - Trailing attributes are ignored. The real-kernel recordings carry 36 bytes of them.
- **Addresses:** `netip.AddrFrom4`/`AddrFrom16` never carry a zone, including link-local (#162 (d)). A v4-mapped bind stays IPv6.
- **Host namespace only:** this follows from the transport opening its socket in the agent's own namespace (TASK-274). Nothing here reads another namespace.
- **Order** (#163 (e)): protocol text, then port numerically, then `netip.Addr.Compare` (IPv4 before IPv6, then bytes), then inode.
- **Duplicates:** `Select` sorts a copy, drops exact key repeats (#162 (f)) and then cuts at `limit`. `truncated` is computed after the dedupe. `MaxSockets` = 2,000 (REQ-301).

**Malformed input never yields partial items:** every error path in `ParseReplies` returns `nil, false, err`. That covers:
- a short header;
- a length below 16 or past the buffer;
- a wrong sequence number;
- a short or positive `NLMSG_ERROR`;
- `NLMSG_OVERRUN`;
- an unknown type;
- a short `inet_diag_msg` or the wrong family;
- data after `DONE`;
- a negative errno in `DONE` or `NLMSG_ERROR`.

The tester's plant CHK-M12-390 is red. The fuzz target asserts `err != nil ⇒ items == nil && !done` over all four dumps.

**Error wrapping:** every error wraps with `%w`, either `ErrMalformed` or `syscall.Errno`, so `errors.Is(err, fs.ErrPermission)` works for TASK-275's "netlink: permission denied" class (#163 (h)). No message carries socket data.

**Security invariants and PD-52:**
- No socket, bind, listen, connect or syscall invocation. `syscall` is used only for the `Errno` type.
- The kernel ABI constants are local, so the PD-52 single-socket exception stays with TASK-274's `sockdiag_linux.go`.
- The forbidigo rules (`syscall.(Listen|Socket|Bind)`) are not touched, and the lint run is clean.
- No process start, no file read and no logging.

**Scope:** one file, about 180 code lines (estimate 190). Nothing unused: `ErrMalformed`, `Dump.Seq` and `MaxSockets` are part of the approved interface.

**Tests:**
- 28 cases on recorded and hand-built replies, with constants restated from the kernel headers rather than imported from the code.
- Malformed shapes are tried with 0, 1 and 2 valid messages in front.
- The order is checked over 50 seeded shuffles, with the 2,000/2,001 boundaries and dedupe before the cut.
- 9 plants are red: UDP port 0, partial items, text order, v6 first, inode ignored, truncated always false, zone added, dedupe removed, TCP in any state.
- The tester's correction about unaligned `nlmsg_len` is right: `nlmsg_len` excludes padding, so the code reads the next message at `NLMSG_ALIGN(len)` and accepts a last message without padding. The `//nolint:gosec` marks are test-only and each one is explained.

## Findings

1. **carry-over to TASK-274 (not a defect of this task):** `ParseReplies` is all-or-nothing per datagram, but a dump spans several reads. TASK-274's transport must throw away the items of every earlier read of all four dumps when any later read errors, and report the source as failed (`null` plus `raw.errors`, TS §3.4 L248). Otherwise a mid-dump error would send a partial list as if it were complete. Fix: put this in the TASK-274 brief and make it an acceptance test there. Nothing changes in this file.
2. **nit (TASK-274):** the codec ignores `NLM_F_DUMP_INTR` (0x10) in reply flags, which the kernel sets when the table changed during the dump. `Select`'s dedupe already covers repeated entries. The transport could retry the dump once when the flag is seen, but the spec does not require it.
3. **nit:** `sockdiag.go:233-237` `nlInt` uses `binary.Decode` and discards its error. `int32(binary.NativeEndian.Uint32(p[:4]))` would be simpler, with no ignored error. Optional.
4. **nit:** line 14 refers to `sockdiag_linux.go`, which TASK-274 will add. That is fine once W2 lands.
5. **nit (tester or lead):** the `.bin` fixtures are detected as binary only because they contain NUL bytes. An explicit `*.bin binary` line in `.gitattributes` would make that certain (see the test report's note).

No blocking or should-fix findings. Item 1 is a requirement on TASK-274, where the transport is built; it is not a defect in this pure codec. The second approval (PD-53) is still to come.
