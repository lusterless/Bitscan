# TASK-268 IMPL: `sock_diag` codec (pure)

REQ-299 (1), REQ-301. Spec: TS §3.4 L241, L247; #162 (d), (f), (g); #163 (e). Plan: `work/plans/M12-breakdown.md` D1.

## Files

- `agent/internal/inventory/sockdiag.go` (new, 237 lines incl. comments). No other file changed.

No socket, syscall or `x/sys/unix` call: kernel ABI constants are defined locally so the file builds on every OS (checked with `GOOS=windows go build ./internal/inventory`).

## API (TASK-274 and TASK-275 build on it)

```go
const MaxSockets = 2000
var ErrMalformed error
type Socket struct { Protocol string /* "tcp"|"udp" */; Address netip.Addr; Port uint16; UID uint32; Inode uint32 }
type Dump struct { Family uint8; Protocol string; Seq uint32; Message []byte }
func BuildRequests() []Dump
func ParseReplies(b []byte, d Dump) (items []Socket, done bool, err error)
func Select(items []Socket, limit int) (kept []Socket, truncated bool)
```

**Change from the plan's sketch** (`BuildRequests() [][]byte`, `ParseReplies(b)`): `inet_diag_msg` does not carry the protocol, so the parser has to know which dump a reply belongs to. `BuildRequests` therefore returns `Dump` values (family, protocol, sequence number, message bytes) and `ParseReplies` takes the `Dump`. The transport (TASK-274) sends `d.Message` and passes the same `d` to `ParseReplies` for each datagram until `done`.

## Behaviour

- Requests: four `SOCK_DIAG_BY_FAMILY` messages (72 bytes: `nlmsghdr` + `inet_diag_req_v2`), `NLM_F_REQUEST|NLM_F_DUMP`, pid 0, seq 1–4, in this order: TCP/AF_INET, TCP/AF_INET6 (`idiag_states = 1<<10` LISTEN), UDP/AF_INET, UDP/AF_INET6 (`1<<7` CLOSE). No extensions requested; zero sockid. Native byte order (amd64 is the only supported host).
- Parsing one datagram: several messages per read; 4-byte alignment (the last message may lack padding); `NLMSG_NOOP` skipped; `NLMSG_DONE` sets `done` (a negative int in its payload is a wrapped `syscall.Errno`; any bytes after DONE are `ErrMalformed`); `NLMSG_ERROR` with a negative code → `fmt.Errorf("sockdiag: netlink error: %w", syscall.Errno)`, so `errors.Is(err, fs.ErrPermission)` works and the text is e.g. "sockdiag: netlink error: permission denied"; error 0 (ack) skipped; a positive code, `NLMSG_OVERRUN`, an unknown type, a wrong sequence number, a header shorter than 16 bytes, a length below 16 or past the buffer, an `inet_diag_msg` shorter than 72 bytes, or a family different from the dump's → wrapped `ErrMalformed`. **On any error no items are returned (nil).**
- Filter: TCP kept only in state LISTEN (10); UDP only in state CLOSE (7) with local port ≠ 0 (#162 (g)). Kernel filters by state already; this is a second check.
- Address: `netip.AddrFrom4` / `AddrFrom16` of the source address; no zone ever (#162 (d)), link-local v6 included. A v4-mapped v6 bind stays a v6 address (`::ffff:a.b.c.d`). Port is big-endian, uid and inode native.
- `Select`: sorts a copy by protocol text, port, address (`netip.Addr.Compare`: every IPv4 before every IPv6, then bytes), inode (#163 (e)); drops exact repeats of the `(protocol, address, port, inode)` key, because the manager answers 422 to duplicates (#162 (f)) and a kernel dump can repeat an entry; then keeps the first `limit`. `truncated` is true only when more than `limit` remain after the dedupe. Never returns nil (an empty slice instead). Callers pass `MaxSockets`.

## Gates (from `agent/`, Linux, go1.27.2)

- `gofmt -l .`: empty.
- `go vet ./...`: OK.
- `CGO_ENABLED=0 go build ./...`: OK; `GOOS=windows CGO_ENABLED=0 go build ./internal/inventory/`: OK.
- `golangci-lint run ./...` with `$(go env GOPATH)/bin/golangci-lint` (2.14.0, built with go1.27.2; the one in `/usr/local/bin` was built with go1.25 and refuses the config): **0 issues** for the whole module (final run). `GOOS=windows golangci-lint run ./internal/inventory/`: no finding in `sockdiag.go`.

## For the tester

- A throwaway sanity run (scratch copy, not in the repo) passed: v4 UDP with port 53 kept, port 0 and state ESTABLISHED dropped, `NLMSG_DONE` seen; `NLMSG_ERROR -13` gives `errors.Is(err, fs.ErrPermission)`; `Select` order and dedupe; 20 s fuzz of `ParseReplies` on all four dumps: no panic, no items with an error.
- Recorded reply fixtures need the right `nlmsg_seq` (1–4 by dump index of `BuildRequests()`), or they are rejected as malformed.
- Fuzz target suggestion: `ParseReplies(b, d)` for each `d` in `BuildRequests()`; invariant `err != nil ⇒ items == nil && !done`.

## Duplicates (lead's note, #162 (f))

`Select` is the only path from parsed sockets to the upload, and it removes every repeat of the `(protocol, address, port, inode)` key after sorting (`slices.CompactFunc` on the full sort key, keeping the first), so its output never holds a duplicate key, whatever the dumps returned. A socket seen in both the IPv4 and IPv6 dumps cannot give a duplicate key in practice: the AF_INET dump yields only IPv4 addresses and the AF_INET6 dump only IPv6 ones (a dual-stack `::` listener is reported once, as `::`), so the two entries would differ in `address`; if the kernel ever repeats an entry within or across reads of one dump (a dump restarted during socket churn), the repeat is dropped. `truncated` is computed after the dedupe. Suggested test: the same item twice in `Select`'s input gives one item, and 2,001 items of which two are repeats give 2,000 items and `truncated: false`.
