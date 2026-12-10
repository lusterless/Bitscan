# M12 breakdown: process and listening-socket inventory, release 0.7.0 (planner-m12, 2026-12-10)

On `main` at release 0.6.0 (manager 0.6.0, agent `0.6.0-1`). Owner decision 2026-12-10 (`work/decisions.md`, last row; `work/proposals/process-port-inventory.md`, D1–D7, Q1–Q3), already written into the spec. Full text: `work/requirements.md` "M12", `work/tasks.md` "M12 process and socket inventory", `work/open-questions.md` "M12". This file also holds the design notes D1–D5 the tasks refer to (§3).

## 1. Counts

- **24 REQ** (REQ-293 to REQ-316), **23 TASK** (TASK-264 to TASK-286), **23 test-plan items** (TP-M12-00 to TP-M12-22), **5 waves** plus the gate, **8 new gates** (G88 to G95), **38 mutation rows** (CHK-M12-320 to CHK-M12-373).
- **11 open questions** (#156 to #166) and **6 process decisions** (PD-52 to PD-57), each with a proposed answer. **Two block work:** #156 (owner, spec: column positions) blocks TASK-264 in W1; PD-52 (agent lint exception for the netlink socket) blocks TASK-274 in W2.
- **One migration** (`m0009`), **one agent lint exception** (PD-52), no unit, `.deb` permission, runner, capread or helper change, no new dependency.
- **Two approvals (TS §8.2):** TASK-267, 268, 269, 274, 275, 277 (agent). Recommended (PD-53): TASK-265, 271, 276 (agent-route contract, decode, ingest), as for the M3 agent routes. Lead's second look: TASK-264, 270, 274, 285. User's second look: TASK-280.

## 2. Waves, owners and files

| Wave | Manager a (impl-manager-a) | Manager b (impl-manager-b) | Agent (impl-agent) | Web (impl-web) | Deploy (impl-deploy) |
| --- | --- | --- | --- | --- | --- |
| W1 | 264 migration `m0009` (`bm/db/migrations/versions/m0009_process_socket_inventory.py`) · 266 search query and CSV, pure (`bm/services/packages/hostdata_query.py`) | 265 agent-route contract and heartbeat `server_version` (`bm/api/agent/schemas.py`, `bm/services/agents/{versions,heartbeat}.py`, `manager/openapi.json`) | 267 wire types (`ag/internal/agent/wire/{wire,decode}.go`) · 268 `sock_diag` codec (`ag/internal/inventory/sockdiag.go`) · 269 process collector (`ag/internal/inventory/{procs,cgroupunit}.go`) | — | — |
| W2 | 270 user-route contract, 501 until filled (`bm/api/user/{host_inventory,hostdata_search,__init__}.py`, `manager/openapi.json`) · 273 search repository (`bm/repositories/hostdata_search.py`) | 271 decode (`bm/services/inventory/decode.py`) · 272 hostdata repository (`bm/repositories/hostdata.py`) | 274 netlink transport + lint exception (`ag/internal/inventory/sockdiag_{linux,other}.go`, `ag/.golangci.yml`) · 275 collection and body (`ag/internal/inventory/{body,users,hostdata}.go`) | — | — |
| W3 | 278 host views and search service (`bm/services/packages/hostdata_read.py`, `bm/services/agents/fleet.py`) | 276 ingest (`bm/services/inventory/{hostdata,ingest,upload}.py`, `bm/repositories/inventory.py`) | 277 gate and loop wiring (`ag/internal/agent/loops/{heartbeat,inventory,servergate}.go`) | 279 client regen + `ReportedNotice` (`wb/api/schema.d.ts`, `wb/components/ReportedNotice.tsx`) | — |
| W4 | 280 fill the six handlers (`bm/api/user/{host_inventory,hostdata_search}.py`) | — | — | 281 host tabs (`wb/screens/{HostProcesses,HostSockets,HostDetail}.tsx`) · 282 search screens (`wb/screens/{SocketSearch,ProcessSearch}.tsx`) | — |
| W5 | 286 README (`README.md`) | 284 version 0.7.0 (`manager/pyproject.toml`, `bm/__init__.py`, `manager/openapi.json`) | — | 283 modes and routing (`wb/screens/PackageSearch.tsx`, `wb/app/{router,routes}.ts(x)`) | 285 changelog `0.7.0-1`, runbooks, `e2e.yml` N−1 (`deploy/debian/changelog`, `deploy/runbooks/{manager-operations,agent-install}.md`, `.github/workflows/e2e.yml`) |
| Gate | security suite, nightly M12 rows, `compat-a`, `compat-b`, coverage, mutation table, closing review | | | | |

Every wave is file-disjoint. Files written in more than one wave, never in one: `manager/openapi.json` (265 W1, 270 W2, 284 W5), `bm/api/user/host_inventory.py` and `hostdata_search.py` (270 W2 declares, 280 W4 fills). Testers: tester-m12 (manager), tester-m12a (agent, Linux-only and root rows), tester-m12w (web, per wave), tester-m12e (nightly and compat).

**Dependency spine.** `265 → 270 → 279 → 281, 282 → 283`; `266 → 270`; `266 → 273 → 278 → 280 → 284, 285, 286`; `264 → 272, 273`; `265 → 271 → 276 → 285`; `272 → 276, 278`; `268 → 274 → 277 → 285`; `267, 268, 269 → 275 → 277`. Acyclic; longest paths five waves. G16 is red between TASK-265 and TASK-279 (as in M9 and M11).

## 3. Design notes

### D1 Agent socket collection (TASK-268, 274; REQ-299, REQ-301, REQ-304)

- Spec: "Netlink `sock_diag` (as `ss -H -tuln -e`): TCP sockets in `LISTEN` and UDP sockets in `UNCONN` bound to a port, IPv4 and IPv6, in the host network namespace only … Per socket: protocol, local address, port, owning uid, user name and socket inode. The owning process is **not** collected" (TS §3.4 L241).
- `sockdiag.go` (pure, no syscalls): `BuildRequests() [][]byte` for four dumps (`AF_INET`, `AF_INET6`) × (`IPPROTO_TCP` with `idiag_states = 1<<TCP_LISTEN`, `IPPROTO_UDP` with `1<<TCP_CLOSE`), `NLM_F_REQUEST|NLM_F_DUMP`, no extensions requested (uid and inode are in the base `inet_diag_msg`); `ParseReplies(b []byte) ([]Socket, done bool, err error)` handling several messages per read, `NLMSG_DONE`, `NLMSG_ERROR` (wrapped errno), short or misaligned messages (error, never a panic); `Select(items, 2000) (kept []Socket, truncated bool)` with the #163 (e) order. `Socket{Protocol, Address netip.Addr, Port uint16, UID uint32, Inode uint32}`. UDP with port 0 is dropped (not "bound to a port"). Address text is `netip.Addr.String()` without zone (#162 (c)).
- `sockdiag_linux.go`: `func DumpSockets(ctx context.Context) ([]Socket, error)`: `unix.Socket(AF_NETLINK, SOCK_DGRAM|SOCK_CLOEXEC, NETLINK_SOCK_DIAG)`, `unix.Sendto` to `&unix.SockaddrNetlink{Family: AF_NETLINK}` (pid 0, the kernel), `unix.Recvfrom` into a 32 KiB buffer until `NLMSG_DONE`, `SO_RCVTIMEO` from the context deadline (default 10 s), check the sender pid is 0, close with `defer`. No `Bind`, `Connect`, `Listen`. Errors wrapped with `%w`. `sockdiag_other.go`: returns `errors.ErrUnsupported` (keeps the Windows lint and build green).
- Namespace: a netlink socket answers for the network namespace of the process that created it; `bitscan-agent` runs in the host namespace (no `PrivateNetwork=`, `RestrictNamespaces=yes`), so nothing else is needed and the agent never calls `setns`.
- Unit: `bitscan-agent.service` already has `RestrictAddressFamilies=… AF_NETLINK` and `SystemCallFilter=@system-service` (includes `socket`, `sendto`, `recvfrom`). Unchanged.
- **Lint (PD-52):** `agent/.golangci.yml` forbids `^unix\.(Listen|Socket|Bind)$` and `^syscall\.(Listen|Socket|Bind)$` in all non-test agent code (decisions 2026-10-20, TASK-004). The proposed exception: one rule under `exclusions.rules` with `path: ^internal/inventory/sockdiag_linux\.go$`, `linters: [forbidigo]`, `text: unix\.Socket` (only that call; `Bind` and `Listen` stay forbidden there), a comment citing PD-52 and TS §3.4 L241, and a static test that the file's only `unix.Socket` call has the literal arguments `unix.AF_NETLINK` and `unix.NETLINK_SOCK_DIAG`. `TestNoOtherJobSourceStatic` walks only `internal/agent`, so it is unaffected; `TestImportBoundary` still allows `x/sys/unix` in `bitscan-agent` (its comment changes, PD-57).

### D2 Agent process collection (TASK-269; REQ-300, REQ-301)

- Spec: "`/proc/<pid>/stat`, `status` and `cgroup`, user-space processes only (kernel threads, pid 2 and its children, are excluded) … The command line (`/proc/<pid>/cmdline`) and environment (`environ`) are **never** read or sent" (TS §3.4 L242).
- `func ListProcesses(ctx context.Context, proc fs.FS) ([]Process, error)`; the real call passes `os.DirFS("/proc")`. Per numeric directory entry: `fs.ReadFile(proc, pid+"/stat")`, `pid+"/status"`, `pid+"/cgroup"`; plus `stat` (for `btime`) and `self/auxv` (for `AT_CLKTCK`, type 17; fallback 100) once per run. Nothing else is opened. `ctx` is checked between pids.
- `stat`: `comm` is the text between the first `(` and the **last** `)` (a `comm` may contain `)` and spaces); fields after it: state, ppid (field 4), starttime (field 22). `status`: `Uid:` first value (real uid, #163 (c)). Kernel threads: pid 2, and ppid 2 (#163 (g)). `started_at = btime + starttime / CLK_TCK`, UTC, whole seconds (#163 (b)). A pid whose file is gone (`fs.ErrNotExist`, `ESRCH`) is skipped; any other read error fails the source (→ `null`, `raw.errors`).
- `cgroupunit.go`: `func UnitFromCgroup(content string) *string` per #164.
- Order by pid; keep the first 5,000 and set `truncated` (#163 (e)).
- Tests use a recording `fs.FS` that fails the test on any path outside `<pid>/{stat,status,cgroup}`, `stat`, `self/auxv` and the directory read of `.`.

### D3 Tri-state members on both sides (TASK-265, 267, 271; REQ-295)

- Spec: "a missing member means an agent older than 0.7.0, `null` means the source failed; in both cases the manager keeps that host's previous rows" (TS §6.5 L1416).
- Go: `type Member[T any] struct { State MemberState; Truncated bool; Items []T }` with `Absent`, `Failed`, `Present`; `InventoryBody` gets a `MarshalJSON` that writes the existing fields unchanged and adds `"listen_sockets"` / `"processes"` only when not `Absent` (`null` for `Failed`). With both `Absent`, the JSON is byte-identical to 0.6.0 (TP-M12-16 checks it).
- Python: the members are `ListenSockets | None` and `Processes | None` with default `None`; `"listen_sockets" in model.model_fields_set` tells missing from null; `DecodedInventory` carries an enum per member (`MISSING`, `NULL`, `PRESENT`). Extra keys stay forbidden (`_Closed`).

### D4 Ingest and socket history (TASK-272, 276, 278; REQ-297, REQ-298, REQ-305)

- Spec: "When the upload carries processes or listening sockets (not `null` and not missing), it replaces that host's `agent_process` or `agent_listen_socket` rows and sets `os_info.processes_reported_at` or `sockets_reported_at`; when the set of `(protocol, address, port)` differs from the previous upload, it records the added and removed sockets in `inventory_snapshot.sockets_added` and `sockets_removed`, writing a snapshot for that upload even when `list_sha256` is unchanged" (TS §3.4 L249).
- In the existing upload transaction, after `os_info` and packages: (1) if sockets present: `old = stored_socket_keys(agent)`; `upsert_sockets(agent, items, now)` (ON CONFLICT on the primary key keeps `first_seen_at`, sets `last_seen_at = now`, `uid`, `user_name`), `delete_sockets_not_in(agent, keys)`; `set_sockets_reported(agent, now, truncated)`; `diff = keys(items) − old`, `old − keys(items)` unless `sockets_reported_at` was null (first report, #157). (2) if processes present: delete the host's rows, insert the new set, `set_processes_reported(agent, now, truncated)`. (3) snapshot: if `list_sha256` changed or the socket diff is non-empty, one `insert_snapshot` with the package lists (empty when unchanged) and the socket lists. The `os_info` upsert must not touch the four new columns.
- Reads (#159): the package view (`fleet.py`) uses the latest snapshot with `added <> '[]' OR removed <> '[]'`; the sockets route marks `added` from the latest snapshot with `sockets_added <> '[]' OR sockets_removed <> '[]'`. The ingest comparison of `list_sha256` keeps using the latest snapshot of any kind (a socket-only snapshot carries the current `list_sha256`).
- Concurrency: the M3 upload already serialises per agent (row lock on `agent`); the new writes run inside it.

### D5 Contract first (TASK-265, 270; PD-55)

As PD-48 in M11: the agent-route models and `server_version` (W1) and the six user operations (W2) are declared with their final parameters, auth dependencies and models; user handlers answer 501 `about:blank` after their auth dependency until TASK-280 fills them. The web client is regenerated once (TASK-279) and stays fixed. The 501 handlers never reach `main` (M12 merges as one PR).

## 4. Compatibility plan (TS §8.2 L1520, §8.7 L1604, §8.3 L1537; REQ-314)

| Pairing | Heartbeat | Inventory upload | Expected state |
| --- | --- | --- | --- |
| Manager 0.7.0, agent 0.7.0-1 | Answer carries `server_version: "0.7.0"` (agent ≥ 0.7.0) | Members present (gate open) | Rows stored; tabs show data; searches find the host |
| Manager 0.7.0, agent 0.6.0-1 (`compat-a`) | No `server_version` key (agent < 0.7.0; the 0.6.0 decoder refuses unknown keys) | Members missing (0.6.0 has none) → 204 | Rows untouched (none); `*_reported_at` null; tabs show "Not reported by this agent version"; the host is absent from both searches |
| Manager 0.6.0, agent 0.7.0-1 (`compat-b`) | No `server_version` key (0.6.0 does not know it) | Members missing (gate closed) → 204; 0.6.0 would answer 422 to the members | Inventory stored as in 0.6.0 |
| Manager upgraded 0.6.0 → 0.7.0 under agent 0.7.0-1 | Next answer carries `server_version` | The next upload after that answer carries the members | First report stores rows; no socket snapshot on the first report (#157) |
| Manager rolled back 0.7.0 → 0.6.0 (not supported, documented) | Answer without `server_version` closes the gate | At most one upload between the rollback and the next heartbeat may carry members and get 422 (dropped, `last_error`); the next one is clean | Documented in the runbook |

- Manager side: `services/agents/versions.py` gets `SERVER_VERSION_SINCE = "0.7.0"` and `sends_server_version(agent_version)` with the same rule as `sends_parallel_jobs` (Debian order; non-digit start = older). A `0.7.0~pre…` agent compares below 0.7.0 and would never get `server_version`, which is why PD-54 recommends no `~pre` version in M12.
- Agent side (#165): `server_version` held in memory from the latest successful heartbeat answer; compared as `MAJOR.MINOR.PATCH` integers, ignoring any suffix after the patch number; unparseable, absent, or no answer yet = closed. The agent's first heartbeat happens before its first scheduled inventory upload in the current loops (TASK-277 confirms it); an earlier dpkg-triggered upload simply goes without the members.
- e2e (`e2e.yml`, TASK-285; harness `e2e/m11/compat.py`, tester): N−1 moves from v0.5.7 to **v0.6.0** for both `compat-a` and `compat-b`; the v0.6.0 release must be published with its SHA-256 (PD-54). New rows: `compat-a` heartbeat without `server_version`, inventory 204, `GET /agents/{id}/sockets` `reported_at: null`; `compat-b` every inventory upload answered 204 (manager 0.6.0 would answer 422 to any member) and the inventory job `completed`. Plants CHK-M12-370, -371.
- Release: TASK-284 (manager 0.7.0) and TASK-285 (`0.7.0-1`) land together in W5 so the release workflow's version-agreement step passes; the tag stays the user's step.

## 5. Top risks

1. **Secrets in command lines** (D2). Never opening `cmdline` or `environ` is proven three ways: the recording filesystem (any other path fails), the static string guard, and the canary run on Linux and on the nightly guests (TP-M12-17, 18).
2. **The lint exception** (PD-52). A raw socket call in the agent widens what the 2026-10-20 rule forbids. It is scoped to one file and one call, the family and protocol are pinned by a test, and `Bind`/`Listen`/`Connect` stay forbidden. If the owner prefers no exception, the alternative is a spec change (`/proc/net/{tcp,tcp6,udp,udp6}`), which is slower on hosts with many connections.
3. **Schema reproduction** (#156). The spec places the new `os_info` and `inventory_snapshot` columns before `collected_at`; `ALTER TABLE … ADD COLUMN` appends them, and G19 compares column positions. Until the owner chooses, TASK-264 cannot pass G19 without lowering a gate.
4. **Missing vs null vs present** (D3). A mistake either wipes a host's data on a failed source or an N−1 upload, or leaves stale data marked as current. Covered by contract fixtures on both sides and mutation rows CHK-M12-325, -328, -329, -335.
5. **Compatibility both ways.** A key the other side does not know makes it refuse the whole message (strict decoders on both sides). Both gates have plants (CHK-M12-326, -327, -370, -371).
6. **Package view regression** (#159). Socket-only snapshots would otherwise blank the package "added / removed since last snapshot" view.

## 6. Open items (details in `work/open-questions.md` "M12")

#156 (owner; blocks TASK-264), #157, #158, #159, #160, #161, #162, #163, #164, #165, #166; PD-52 (blocks TASK-274), PD-53, PD-54, PD-55, PD-56, PD-57.
