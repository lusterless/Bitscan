# TASK-268 TEST: `sock_diag` codec (pure)

**Verdict: PASS**

REQ-299 (1), REQ-301. TS §3.4 L241, L247; #162 (d), (f), (g); #163 (e). Rigor: **full** (agent). Impl report: `work/reports/TASK-268-impl.md`. I tested against the interface the lead confirmed: `BuildRequests() []Dump`, `ParseReplies(b, d)` (nil items on any error), `Select(items, limit)` (sort, dedupe, cut), `MaxSockets = 2000`.

## Test files (new)

- `agent/internal/inventory/sockdiag_test.go`: 8 tests plus `FuzzParseReplies`, 28 cases including subtests. Replies are built in the test from the kernel struct layouts, using constants restated from the headers rather than imported from the code.
- `agent/internal/inventory/testdata/sockdiag/*.bin`: 6 datagrams **recorded from this host's 6.18 kernel**, with real listeners open on 127.0.0.1:47411/tcp and 127.0.0.1:47413/udp. The scratch recorder is `scratchpad/rec/main.go` and is not in the repo. The expected values come from an independent Python decoder.

  The recordings show two real-kernel behaviours that the hand-built cases alone would have missed:
  - every `inet_diag_msg` carries 36 bytes of attributes, even with no extension bits requested;
  - `NLMSG_DONE` arrives in its own read.

  This sandbox has no IPv6 (`EAFNOSUPPORT`), so the v6 recordings are DONE-only. The v6 listeners are covered by the built replies.

## Commands and counts (from `agent/`, Linux, Go 1.27.2)

| Run | Command | Result |
| --- | --- | --- |
| New tests | `go test -count=1 -run 'TestBuildRequests\|TestParse\|TestSelect\|FuzzParseReplies' ./internal/inventory/` | 28/28 passed, 0 failed, 0 errors, 0 skipped |
| Stability | same filter, `-count=3` | ok |
| Fuzz (CHK-M12-086) | `go test -run '^$' -fuzz FuzzParseReplies -fuzztime 60s ./internal/inventory/` | PASS: 4,610,087 execs, 41 interesting inputs, no failure |
| Affected | `go test -count=1 ./internal/inventory/`. `sockdiag.go` has no caller yet; TASK-274 adds one. | 140/141 passed, 0 failed, 1 skipped (`TestWatchPermissionDeniedReturnsError`, root-only, pre-existing) |
| Format, vet | `gofmt -l internal/inventory`; `go vet ./internal/inventory/` | nothing printed; clean |
| Lint | `$(go env GOPATH)/bin/golangci-lint run ./internal/inventory/...` (v2.14.0, go1.27.2) | 0 issues. The first run had 7 gosec findings in my test file: G115 on test-built lengths and codes, G304 on testdata reads, G404 on the seeded shuffle. I marked each with a specific explained `//nolint:gosec`, following the repo convention. No product finding. |

## Mutation plants

Each plant ran in a scratch copy (`scratchpad/plant268/`), after a green control run.

| Plant | Change | Result |
| --- | --- | --- |
| CHK-M12-389 | UDP port 0 kept | red: `TestParseFilters` |
| CHK-M12-390 | items decoded before a malformed message returned (both the diag-message and length paths) | red: `TestParseMalformed` |
| CHK-M12-391a | address compared as text (`10.0.0.10` before `10.0.0.2`) | red: `TestSelectOrderAndCut` |
| CHK-M12-391b | IPv6 before IPv4 | red: `TestSelectOrderAndCut` |
| CHK-M12-391c | inode ignored in the order | red: `TestSelectOrderAndCut` |
| CHK-M12-324 | `truncated` always false | red: `TestSelectOrderAndCut` |
| extra | link-local v6 given a zone from `idiag_if` | red: `TestParseBuiltReplies`, `TestParseFilters` |
| extra | dedupe removed | red: `TestSelectOrderAndCut` |
| extra | TCP kept in any state | red: `TestParseFilters` |

## Acceptance coverage

- **CHK-M12-238.** Exactly four 72-byte requests:
  - type 20, flags `0x301`;
  - seq 1–4, distinct and equal to `Dump.Seq`;
  - in order: v4 TCP, v6 TCP, v4 UDP, v6 UDP;
  - states `1<<10` (TCP) and `1<<7` (UDP);
  - ext 0 and a zero sockid;
  - each call returns fresh buffers.
- **CHK-M12-239.**
  - The recorded kernel replies decode to the exact sockets.
  - The built replies cover: v4 and v6 TCP, v4 and v6 UDP, v4-mapped `::ffff:10.1.2.3`, the wildcards `0.0.0.0` and `::`, port big-endian (0xFF01), and uid and inode at their extremes (uint32 max).
  - Attributes after the struct are ignored.
  - A recorded reply given to the wrong dump is refused on seq.
- **CHK-M12-240.**
  - Several messages in one buffer, with `NLMSG_NOOP` skipped.
  - A dump split over two reads.
  - `DONE` with or without a payload sets `done`.
  - Data after `DONE` gives `ErrMalformed` with no items.
  - An empty read gives no items, not done.
- **CHK-M12-241.** `EPERM` and `EACCES` match `errors.Is(fs.ErrPermission)`. `ENOENT` arriving after a valid item gives that errno and no items. `DONE` carrying −EINTR gives the errno. None of these are reported as `ErrMalformed`. An ack (0) is skipped. A positive code, a short `NLMSG_ERROR` and `NLMSG_OVERRUN` are malformed.
- **CHK-M12-242.** These 10 malformed shapes are each tried with 0, 1 and 2 valid messages in front:
  - a 15-byte header;
  - `nlmsg_len` 15, 0 or past the buffer;
  - a 71-byte payload;
  - a family mismatch, or family 0;
  - type 99;
  - a wrong seq;
  - 3 trailing bytes.

  Every case gives `ErrMalformed`, nil items and not done.
- **CHK-M12-243.**
  - TCP is kept only in LISTEN; a TCP listener on port 0 is kept.
  - UDP is kept only in CLOSE with port ≠ 0.
  - IPv6 link-local `fe80::1` comes back without a zone, even with `idiag_if` = 7.
- **CHK-M12-244.**
  - The #163 (e) order holds over 50 seeded shuffles: protocol, port numerically (`9` before `10`), IPv4 before IPv6, address by bytes, inode.
  - 2,000 items: all kept, `false`. 2,001 items: the first 2,000, `true`.
  - 2,001 items with one repeat: 2,000 items, `false` (dedupe happens before the cut, #162 (f)).
  - The same address and port with different inodes: both kept.
  - nil input gives an empty non-nil slice; the input is not reordered; limit 0 gives empty and `true`.
- **CHK-M12-086.** The 60 s fuzz runs over all four dumps with the testdata as seeds. It checks four invariants: an error never comes with items or `done`, every item matches its dump's protocol and family, no zone and no UDP port 0 is kept, and `Select` never keeps more than 2,000 items.

## Notes

- **Plan wording (CHK-M12-240 and -242), the tester's own correction.** The plan lists "not 4-aligned" as malformed. In the netlink ABI, `nlmsg_len` excludes the trailing padding, so an unaligned length is legal. The test therefore checks that the next message is read from the aligned offset, and that a last message without its padding is accepted. This is not a spec question.
- **`.gitattributes`.** The new testdata files are binary (`*.bin`). `* text=auto` already detects them as binary because they contain NUL bytes. An explicit `*.bin binary` line would make that certain; that file is not mine to edit.
- `Socket.Inode` is `uint32` (the kernel's sock_diag inode). It fits within the manager's 2^53−1 bound.

## Rows for `tests/m12/report.md`

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-238 | `go test -count=1 -run TestBuildRequests ./internal/inventory/` | PASS | 4 × 72-byte requests; type 20, flags 0x301, seq 1–4, states 1<<10 and 1<<7, ext 0 |
| CHK-M12-239 | `-run 'TestParseRecordedKernelReplies\|TestParseBuiltReplies'` | PASS | 6 replies recorded from the 6.18 kernel decode exactly; v4, v6, v4-mapped, wildcards, big-endian port |
| CHK-M12-240 | `-run TestParseMultiMessageAndSplitDumps` | PASS | multi-message, split dump, DONE, data after DONE refused, unaligned length per ABI |
| CHK-M12-241 | `-run TestParseNetlinkErrors` | PASS | EPERM/EACCES as `fs.ErrPermission`, ENOENT, DONE −EINTR; ack skipped |
| CHK-M12-242 | `-run TestParseMalformed` | PASS | 10 shapes × 3 prefixes: `ErrMalformed`, nil items |
| CHK-M12-243 | `-run TestParseFilters` | PASS | TCP LISTEN only, UDP CLOSE and port ≠ 0, link-local without zone |
| CHK-M12-244 | `-run TestSelectOrderAndCut` | PASS | #163 (e) order over 50 shuffles; 2,000/false, 2,001/true, repeat deduped before the cut |
| CHK-M12-086 | `go test -run '^$' -fuzz FuzzParseReplies -fuzztime 60s ./internal/inventory/` | PASS | 4,610,087 execs, no failure |
| CHK-M12-389 | plant: UDP port 0 kept | red | `TestParseFilters` |
| CHK-M12-390 | plant: items returned before a malformed message | red | `TestParseMalformed` |
| CHK-M12-391 | plants: text order, v6 first, inode ignored | red | `TestSelectOrderAndCut` (3/3) |
| CHK-M12-324 | plant: `truncated` always false (TASK-268 half) | red | `TestSelectOrderAndCut` |
| lint | gofmt, vet, golangci-lint v2.14.0 (GOPATH binary) | PASS | 0 issues |
| affected | `go test -count=1 ./internal/inventory/` | PASS | 140/141 passed, 0 failed, 1 skipped (root-only watch test) |
