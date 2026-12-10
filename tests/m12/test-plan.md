# M12 test plan (process and listening-socket inventory, release 0.7.0)

Owners: **tester** (this session: manager, agent and the W1 rows; TP-M12-00 to -17, -21, -22), with the role split of `work/tasks.md` "M12 owner and review notes" available (tester-m12 manager, tester-m12a agent and root rows, tester-m12w web, tester-m12e nightly and compat; TP-M12-18 to -20). Written 2026-12-10 from `work/tasks.md` "M12 process and socket inventory" (TASK-264 to TASK-286 acceptance tests, design notes D1 to D5, TP-M12-00 to -22, gates G88 to G95, the mutation table CHK-M12-320 to -373, the coverage matrix), `work/plans/M12-breakdown.md` (§3 D1 to D5, §4 compatibility plan, §5 risks), `work/requirements.md` REQ-293 to REQ-316, the answers in `work/open-questions.md` "M12" (#156 to #166, PD-52 to PD-57) as agreed by the owner on 2026-12-10 (`work/decisions.md`, last two rows: every proposed answer; #156 (a) the six columns appended after `collected_at`; PD-52 (a) one path-scoped `unix.Socket` exclusion), and the spec (TS §1.1 G2 L14, §2.3 L148, §3.3 L207, §3.4 L235, L241–L252, §5.2 L905–L975 and grants L1200–L1208, §5.3 L1242–L1244, §6.1 L1261, L1269, §6.2 L1315–L1316, L1324–L1325, L1342, §6.5 L1377, L1415–L1416, §7.5 L1461–L1472, §8.1 L1511, §8.3 L1537). Written **before any M12 product code was read**. Names below are the interfaces of the breakdown §3; where the code names something differently the row keeps its expected value and the task report says which name it bound to. Results go to [report.md](report.md) (one row per check, folded from `work/reports/TASK-###-test.md`).

`bm/` means `manager/bitscan_manager/`; `mt/` means `manager/tests/`; `ag/` means `agent/`; `wb/` means `web/src/`.

## Conventions

- Type: **CODE** = static gate, unit, property or fuzz test on the tree (no database, no running service). **APP** = the real code running: the manager against a real PostgreSQL 16 through the Testcontainers harness (TS §5.2 Bootstrap, then `bitscan-manager db migrate` as `bitscan_migrate` with `SET ROLE bitscan_owner`) or through the real routes of `create_app`; the agent's real Linux collectors against the real kernel; the web app with the mocked generated client.
- Where: **X** = the Linux session `/home/user/Bitscan` (root, Go 1.24.7, golangci-lint, Node 22, Python 3.12 venv in the scratchpad installed with `pip install --require-hashes -r manager/requirements-dev.txt`, then `pip install --no-deps -e manager`; `CI=true`, nothing skipped). **PG** = a Linux host with a running Docker daemon (WSL2 with Docker, or the CI runner), pytest-xdist with one PostgreSQL container per worker, `CI=true`. **R** = root on Linux (X qualifies: `unshare -n` works) or the dedicated root CI step. **VM** = the nightly guests (Ubuntu 22.04 and 24.04, amd64). **CI** = GitHub Actions only.
- PostgreSQL rows connect as `bitscan_app` for the code under test. Rows the code reads but does not write are written by the test as **owner** (`bitscan_migrate` + `SET ROLE bitscan_owner`), never as a superuser, through the TP-M12-02 builder (`mt/m12_pg_fixtures.py`).
- **Row checksum** = `md5(string_agg(t::text, '|' ORDER BY <pk>))` per table, read as owner. "Unchanged" = equal checksums for `os_info`, `agent_package`, `inventory_snapshot`, `agent_process`, `agent_listen_socket`.
- **Canary** (TS §8.3 L1537; REQ-300 (3)): a fresh random marker per run, `BSCANARY_<32 hex>`, placed in a child process's arguments (`argv[1..]`, never `argv[0]`) and in its environment (`BSCANARY_ENV=<marker>`), the child kept alive (blocked on a pipe) for the whole inventory run. "Absent" = the marker, its base64 and its hex are found in none of: the gzip-decoded upload body, every file under the agent's state directory and spool (recursive, binary search), the agent's log output. The child's `comm` **must** be present in the upload, so a collector that lists nothing cannot pass.
- **Recording filesystem** (D2): an `fs.FS` wrapper that records every `Open`/`ReadFile`/`ReadDir` path and fails the test on any path other than `.`, `stat`, `self/auxv`, `<pid>/stat`, `<pid>/status`, `<pid>/cgroup`.
- **Marker strings** for log checks: a `comm` `bsmarkC0mm`, a `user_name` `bsmarkuser`, a `systemd_unit` `bsmark.service`; "leaves no trace" = absent from every `caplog` record (message, args, every attribute), `capsys`, every raised exception's chain, every problem detail and every audit `detail`.
- **Time** is never waited out (decisions 2026-10-26): `now` is passed in or comes from the clock double; races use two sessions at a held lock or a `threading.Barrier`, with a `pg_locks` probe polled at 20 ms with a 10 s bound; Go tests use contexts and fakes, never sleeps for ordering.
- **Planted violations** are made in a throwaway copy (`/tmp/claude-…/scratchpad/m12-mut-<chk>` on X, the same under `/root/m12t` on PG), never in the worktree. The unmodified copy is green first. "Red" = non-zero exit **and** the named test fails for the planted reason. A copy is deleted after its row is recorded.
- **Results are totals**: `passed/total`, plus failed, errors, skipped. A failing test is re-run alone by node id (`pytest path::test`, `go test -run '^TestX$'`) after the fix, as its own row (`1/1 passed`).
- Every expected value comes from the spec or an approved answer, never from the implementation. A behaviour the spec leaves open is **recorded, not asserted**, and goes to `main` under "Questions".
- Secrets: no token, password or DSN is printed or saved; `bs[uaek]_` strings are masked in every row.

## Expected values (spec and approved answers)

| Item | Expected | Source |
| --- | --- | --- |
| New tables | `agent_listen_socket(agent_id UUID FK ON DELETE CASCADE, protocol VARCHAR(4) CHECK IN ('tcp','udp'), address INET, port INTEGER CHECK 0–65535, uid BIGINT, user_name VARCHAR(64) NULL, inode BIGINT, first_seen_at, last_seen_at TIMESTAMPTZ NOT NULL, PK (agent_id, protocol, address, port, inode))`, `ix_agent_listen_socket_port (port, protocol)`; `agent_process(agent_id UUID FK CASCADE, pid INTEGER, ppid INTEGER, uid BIGINT, user_name VARCHAR(64) NULL, comm VARCHAR(16) NOT NULL, started_at TIMESTAMPTZ NOT NULL, systemd_unit VARCHAR(255) NULL, PK (agent_id, pid))`, `ix_agent_process_comm_trgm` GIN `gin_trgm_ops` | TS §5.2 L950–L975 |
| New columns (appended, #156 (a)) | `os_info`: after `collected_at`, in order `processes_reported_at TIMESTAMPTZ NULL`, `sockets_reported_at TIMESTAMPTZ NULL`, `processes_truncated BOOLEAN NOT NULL DEFAULT false`, `sockets_truncated BOOLEAN NOT NULL DEFAULT false`; `inventory_snapshot`: after `collected_at`, `sockets_added`, `sockets_removed` `JSONB NOT NULL DEFAULT '[]'` | TS §5.2 L909–L912, L945–L946; #156 (a) |
| Grants | `bitscan_app`: SELECT, INSERT (default), UPDATE and DELETE on both new tables; still no UPDATE on `inventory_snapshot`; `bitscan_retention`: SELECT on both new tables, no DELETE on either (no retention rule); nothing else changes | TS §5.2 L1202–L1208, §5.3 L1242–L1244 |
| Heartbeat `server_version` | present, equal to `bm.__version__`, iff `agent_version` compares ≥ `0.7.0` in Debian order (`versions.compare`; a version not starting with a digit is older): absent for `0.6.0-1`, `0.6.9`, `0.7.0~pre1-1`, `dev`; present for `0.7.0`, `0.7.0-1`, `0.8.0-1`, `1.0.0`; response keys ⊆ `job_pull_seconds, max_parallel_plugins, max_parallel_jobs, server_time, server_version`; `max_parallel_jobs` rule (≥ 0.5.0) unchanged; format `^[0-9]+\.[0-9]+\.[0-9]+([.+~-][0-9A-Za-z.+~-]*)?$`, ≤ 32 characters | TS §3.3 L207, §6.5 L1377; REQ-294; #165 (a), (d) |
| Members (wire) | `listen_sockets`, `processes`: each missing, `null`, or exactly `{truncated: bool, items: [...]}` (both keys required); socket item keys exactly `protocol, address, port, uid, user_name, inode`; process item keys exactly `pid, ppid, uid, user_name, comm, started_at, systemd_unit`; any other key → 422 | TS §6.5 L1415–L1416; REQ-295 |
| Field bounds (manager) | `protocol` `tcp`/`udp`; `address` IPv4 or IPv6 literal, no `%` zone, not a CIDR; `port` 0–65,535 (0 accepted, #162 (g)); `uid` 0–4,294,967,295; `user_name` null or 1–64 characters; `inode` 0–2^53−1 (9,007,199,254,740,991; lead decision 2026-12-10 for TASK-265, builder checklist item 3, JSON-safe integer; replaces #162 (b) 2^63−1; the column stays BIGINT), `ppid` 0–2^31−1; `comm` 1–16 characters, no NUL; `started_at` RFC 3339 **with** offset (naive → 422); `systemd_unit` null or 1–255 characters, no NUL; JSON types strict (a string `port` → 422, a bool for an int → 422) | TS §3.4 L247, §5.2 L950–L975, §6.1 L1269; REQ-296; #162 |
| Count limits | ≤ 5,000 process items and ≤ 2,000 socket items pass; 5,001 / 2,001 → 422 with one audit entry (the existing over-limit refusal class), whatever `truncated` says; no row changes; a refused upload carrying `job_id` moves that job to `failed` | TS §3.4 L247, L252, §6.1 L1269; REQ-296 |
| Duplicates | two sockets with the same `(protocol, address, port, inode)` or two processes with the same `pid` in one upload → 422 | #162 (f) |
| Ingest, present | the host's rows equal the uploaded set; sockets: rows whose PK was stored keep `first_seen_at`, every kept row `last_seen_at = now`, new rows `first_seen_at = last_seen_at = now`, absent rows deleted; processes delete and insert; `*_reported_at = now` (manager receipt time, transaction `now()`), `*_truncated = member.truncated` | TS §3.4 L249; REQ-297; #158 |
| Ingest, missing or null | that member's table rows, `*_reported_at` and `*_truncated` unchanged (checksums equal); the `os_info` replace of the other columns does not touch the four new columns; 204 and job completed as before | TS §3.4 L249, §6.5 L1416; REQ-297 (2), (3) |
| Socket snapshot | written iff the member is present, the host had reported sockets before (`sockets_reported_at` not null before this upload, #157 (b)) and the key set `(protocol, address, port)` differs from the stored set; `sockets_added` / `sockets_removed` = lists of `{protocol, address, port}`; with `list_sha256` unchanged the snapshot has `added = removed = []`, the current `list_sha256` and `package_count`; with both changed, one snapshot holds all four lists; an inode-only change is no change; no snapshot on missing or null | TS §3.4 L249; REQ-298; #157 |
| Views and marks (#159) | package host view: latest snapshot with `added <> '[]' OR removed <> '[]'`; sockets route: `added: true` iff the socket key is in `sockets_added` of the latest snapshot with `sockets_added <> '[]' OR sockets_removed <> '[]'`, `added_since` = that snapshot's `collected_at` or null; the ingest `list_sha256` comparison uses the latest snapshot of any kind | #159 (a)–(c) |
| Host routes | `GET /api/v1/agents/{id}/processes` → `{processes_reported_at, processes_truncated, items: [{pid, ppid, uid, user_name, comm, started_at, systemd_unit}], next_cursor}` by pid; `GET /api/v1/agents/{id}/sockets` → `{sockets_reported_at, sockets_truncated, added_since, items: [{protocol, address, port, uid, user_name, inode, first_seen_at, last_seen_at, added}], next_cursor}` by `(protocol, port, address, inode)`; `limit` 1–500, default 50; never reported → times null, `truncated` false, `items: []`; unknown or malformed id → 404; tampered cursor → 400 | TS §6.2 L1315–L1316, §6.3 L1347; #161 |
| Socket search | params `port` xor (`port_from` and `port_to`, inclusive, `from ≤ to`, each 0–65,535), `protocol` `tcp`/`udp`, `address` `any` (default, no filter) / `loopback` (127.0.0.0/8, `::1`, `::ffff:127.0.0.0/104`) / `non_loopback` (everything else, wildcards included) / an exact address, `user` (exact `user_name`, null names never match), `os`, `tag`, `host`, `agent_id` (§7.1 parsing), `group_by` `port` → `{protocol, port, host_count}` / `host` → `{agent_id, hostname, socket_count}`; rows exactly `{protocol, address, port, user_name, agent_id, hostname, last_seen_at}`, distinct on `(agent_id, protocol, address, port, user_name)` with the latest `last_seen_at`; order `(port, protocol, address, hostname, agent_id)`; `{items, next_cursor}`, `limit` 1–500 | TS §7.5 L1465–L1471; REQ-306; #160 (a)–(h) |
| Process search | `q` (substring of `comm`, ≥ 3 characters) xor `name` (exact `comm`), `user`, `unit` (exact), host filters, `group_by` `name` → `{comm, host_count}` / `host` → `{agent_id, hostname, process_count}`; rows exactly `{comm, pid, user_name, systemd_unit, started_at, agent_id, hostname}`; order `(comm, hostname, agent_id, pid)` | TS §7.5 L1466–L1471; REQ-307; #160 |
| Search 400 rules | `port` with `port_from` or `port_to`; only one of `port_from`/`port_to`; `port_from > port_to`; a port < 0 or > 65,535 or not an integer; unknown `protocol`, `address` (not a mode and not an IP literal), `group_by`; `q` with `name`; `q` of 0–2 characters; a cursor from other filters or other `group_by`; `limit` 0 or 501 | TS §7.5 L1470; #160 (e), (h) |
| Search hosts | only hosts with `*_reported_at` not null and not `decommissioned` or `awaiting_approval` | TS §7.5 L1471; #160 (j) |
| CSV | `/sockets/search.csv`, `/processes/search.csv`: same rows as JSON for the same filters and `group_by`, whole set, header = the row keys in TS §7.5 order (group header = group row keys), `text/csv` UTF-8 without BOM, CRLF, every cell (header too) through M5 `escape_cell` then RFC 4180 quoting, `Content-Disposition: attachment; filename="sockets.csv"` / `"processes.csv"`, ≤ 100,000 rows else 400 before any CSV byte | TS §6.3 L1356, §7.5 L1470; REQ-308; #84, #160 (i) |
| Formula triggers | a cell starting with `=`, `+`, `-`, `@`, a tab, a CR, or whitespace followed by one of these gets a leading `'` | TS §6.3; security invariants |
| Auth | the six user operations: viewer, operator, admin with session or API token → 200 (501 between TASK-270 and TASK-280); no token, revoked token, `bsa_`, `bse_` → 401; the agent inventory route still accepts only the agent's own `bsa_` | TS §6, §6.2 |
| Agent sockets | one `AF_NETLINK`/`NETLINK_SOCK_DIAG` socket; four dumps (`AF_INET`, `AF_INET6`) × (TCP state mask `1<<TCP_LISTEN`, UDP `1<<TCP_CLOSE`), `NLM_F_REQUEST|NLM_F_DUMP`; UDP with port 0 dropped; address `netip.Addr.String()` without zone; host namespace only; no `Bind`, `Listen`, `Connect`; per socket `protocol, address, port, uid, user_name, inode` | TS §3.4 L241; REQ-299; D1; #162 (d), (g) |
| Agent processes | per numeric `/proc` entry only `stat`, `status`, `cgroup`, plus `/proc/stat` and `/proc/self/auxv` once; `comm` = text between the first `(` and the **last** `)`, invalid UTF-8 → U+FFFD, ≤ 16 characters, never split inside a character; `ppid` = stat field 4; `uid` = first `Uid:` value (real); `started_at` = `btime + field22 / AT_CLKTCK` (auxv type 17, fallback 100), UTC, whole seconds, RFC 3339; kernel threads = pid 2 and ppid 2; vanished pid (`ErrNotExist`, `ESRCH`) skipped; any other read error fails the source | TS §3.4 L242; REQ-300; D2; #163 (a)–(c), (f), (g) |
| Systemd unit | from the `0::` line (v1-only host: `name=systemd:`), the **last** segment ending `.service` or `.scope`; null when none or > 255 bytes. `/system.slice/nginx.service` → `nginx.service`; `/user.slice/user-1000.slice/session-3.scope` → `session-3.scope`; `/user.slice/user-1000.slice/user@1000.service/app.slice/foo.service` → `foo.service`; `/system.slice/docker-<id>.scope` → `docker-<id>.scope`; `/init.scope` → `init.scope`; `/` → null | #164 |
| Agent order and truncation | processes by pid ascending; sockets by `protocol` text (`tcp` < `udp`), `port` numeric, then every IPv4 before every IPv6 address, each by bytes, then `inode`; > 5,000 / > 2,000 → the first 5,000 / 2,000 in that order and `truncated: true`; exactly 5,000 / 2,000 → `truncated: false` | TS §3.4 L247; REQ-301; #163 (e) |
| Agent user names | `/etc/passwd` only; unknown uid, a name > 64 bytes or invalid UTF-8 → `user_name: null` | #162 (e), #163 (d) |
| Agent failure | a failed source → its member `null` and `os_info.raw.errors.<listen_sockets|processes>` = a short error class (no path list, no process name); packages still uploaded; `ctx` cancel → wrapped error, no upload | TS §3.4 L248; REQ-302; #163 (h) |
| Agent gate | members sent iff the latest successful heartbeat answer (in memory) carried `server_version` whose leading `MAJOR.MINOR.PATCH` integers are ≥ 0.7.0 (suffix ignored); absent, unparseable, older, or no answer since start → both keys **missing** and nothing collected for them; a later answer without the key closes it again | TS §6.5 L1416; REQ-303; #165 (b), (c) |
| Encoding | an `Absent` member is not a key in the JSON; `Failed` encodes `null`; with both absent the body is byte-identical to the 0.6.0 body for the same input | D3; TP-M12-16 |
| Mandatory | no route, setting, role, agent config key, flag or environment variable switches either source off; `agent.yaml` unknown keys (e.g. `collect_processes: false`) refuse start-up; `system_schedule` unchanged | TS §1.1 G2, §3.4 L235, L248, §6.2 L1342; REQ-310 |

## Gate map

| Gate | Checks |
| --- | --- |
| G1–G4 ruff (S608, `re` ban), format, `mypy --strict`, hashed locks | CHK-M12-310; plants -340, -341, -380 |
| G5 services coverage ≥ 85 % (incl. `services/inventory/hostdata.py`, `services/packages/hostdata_*`) | CHK-M12-311; plant -381 |
| G6, G16 OpenAPI byte-identical; client regenerated with no diff | CHK-M12-312, -313; plant -382 |
| G7–G11 gofmt, golangci-lint (PD-52 exception only), vet, `go test ./...`, `CGO_ENABLED=0` build, `go mod verify` | CHK-M12-314; plants -350, -351 |
| G17 / unit checks (`bitscan-agent.service` byte-unchanged) | CHK-M12-315 |
| G18 full manager suite, `CI=true`, 0 skipped | CHK-M12-316 |
| G19 schema diff with `m0009` | CHK-M12-105; plant -383 |
| G30 agent contract suite (Python and Go, same fixtures) | CHK-M12-050 to -056, -230 to -233; plant -326 |
| G34 route walk with the six M12 operations | CHK-M12-215; plant -345 |
| G37–G40 lintian, maintainer scripts 0.6.0-1 → 0.7.0-1, reproducible build, SBOM | CHK-M12-317 |
| G88 M12 manager unit suites | CHK-M12-001 to -079, -080 to -085 |
| G89 M12 PostgreSQL suites | CHK-M12-100 to -179 |
| G90 M12 API suites | CHK-M12-180 to -214 |
| G91 M12 security suite | CHK-M12-215 to -229 |
| G92 M12 agent unit and Linux suites | CHK-M12-086 to -089, -230 to -279 |
| G93 netns row and canary run | CHK-M12-251, -273, -274; plants -333, -334 |
| G94 M12 web suites | CHK-M12-280 to -299; plants -360 to -363 |
| G95 nightly M12 rows, `compat-a`, `compat-b` | CHK-M12-300 to -306; plants -370 to -373 |

## TP-M12-00: phase plan and index

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-000 | CODE | This plan exists, every REQ-293 to REQ-316 acceptance criterion maps to at least one check (matrix at the end), and `tests/test-plan.md` links it | X |

## TP-M12-01: shared contract fixtures (REQ-294, -295, -296) — `mt/contract/fixtures/inventory/*`, `mt/contract/fixtures/heartbeat/*`, Python side `mt/test_m12_contract.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-050 | CODE | Valid inventory bodies: both members present (with a `null` `user_name` and `systemd_unit`, an IPv6 address, port 0 UDP, uid 4,294,967,295, inode 2^53−1 (9007199254740991), pid 2^31−1, a 16-character `comm`, a 64-character `user_name`, a 255-character unit), both `null`, both missing (the 0.6.0 body, byte for byte an M3 fixture), one present + one null, one missing + one present → each accepted by the Python model | X |
| CHK-M12-051 | CODE | Invalid members, each → refused: extra key in a socket item, extra key in a process item, extra key in a member object, `truncated` missing, `items` missing, `items` not a list, a member that is a list, `port` as a string, `port` 65,536, `port` −1, `protocol` `sctp`, address with `%eth0`, address `10.0.0.0/8`, address `not-an-ip`, `uid` 4,294,967,296, `uid` −1, `inode` 2^53 (9007199254740992) and −1, `pid` 2^31, `ppid` −1, `comm` "" and 17 characters and with `\u0000`, `user_name` "" and 65 characters, `systemd_unit` "" and 256 characters and with `\u0000`, naive `started_at`, `started_at` not a date, `truncated` as `"false"` | X |
| CHK-M12-052 | CODE | Missing vs null is kept by the Python model (`model_fields_set`) for each member separately, on all four combinations of (missing, null) | X |
| CHK-M12-053 | CODE | Heartbeat response fixtures: with `server_version` `"0.7.0"` validates in the Python model; without it validates; an extra key (`"command"`) is refused; `server_version` that breaks the #165 pattern or is 33 characters is refused by the model | X |
| CHK-M12-054 | CODE | Fixture manifest updated (`manifest.json`), every new fixture listed with its expected verdict, and no earlier fixture that used `processes`, `listen_sockets` or `server_version` as its "unknown key" example remains (PD-57; replaced ids listed in report) | X |
| CHK-M12-055 | CODE | Duplicate-key fixtures (same socket key + inode twice; same pid twice) marked refused at decode level (not model level, per TASK-271) | X |
| CHK-M12-056 | CODE | Count fixtures generated in-test: 5,000 / 2,000 items valid, 5,001 / 2,001 refused (kept out of the repo as files; generator in `mt/m12_contract_gen.py`) | X |

## TP-M12-02: PostgreSQL fixtures — `mt/m12_pg_fixtures.py`, self-test `mt/test_m12_fixtures_pg.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-100 | APP | Owner-written hosts: reported (both members), never reported (`*_reported_at` null), truncated (both flags), decommissioned and awaiting approval with rows, tagged hosts on two OS versions | PG |
| CHK-M12-101 | APP | Sockets on `127.0.0.1`, `127.5.5.5`, `::1`, `::ffff:127.0.0.1`, `0.0.0.0`, `::`, an exact public v4 and v6; TCP and UDP; `SO_REUSEPORT` duplicates differing only by inode / uid; a null `user_name` | PG |
| CHK-M12-102 | APP | Processes `nginx` on two hosts, `nginx-worker`, `<script>x`, `=cmd|x`, `-x` with unit `-x.service`, `@sum`, tab- and CR-led names, the marker strings | PG |
| CHK-M12-103 | APP | Snapshots: package-only, socket-only, both, and in an order where the latest is socket-only and the one before package-only (for #159) | PG |
| CHK-M12-104 | APP | Helpers: row checksums, a statement spy recording role and statement kind, a grant probe (SQLSTATE `42501` or none), the clock double | PG |

## TP-M12-03: migration `m0009` (TASK-264; REQ-293, REQ-310 (3)) — `mt/test_m0009_pg.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-105 | APP | G19 green on a freshly migrated database: the two tables, both indexes (`ix_agent_listen_socket_port (port, protocol)`, `ix_agent_process_comm_trgm` GIN trigram), the six columns appended **after** `collected_at` in the spec order with types, nullability, defaults, checks and ACLs (REQ-293 (1)) | PG |
| CHK-M12-106 | APP | Grant probes as `bitscan_app`: SELECT, INSERT, UPDATE, DELETE succeed on `agent_listen_socket` and `agent_process`; UPDATE on `inventory_snapshot` refused (42501); DELETE on `os_info` still refused (REQ-293 (2)) | PG |
| CHK-M12-107 | APP | Grant probes as `bitscan_retention`: SELECT both new tables OK; DELETE on both refused (42501); its DELETE on `inventory_snapshot` still OK (REQ-293 (2)) | PG |
| CHK-M12-108 | APP | Upgrade `m0008` → `m0009` with owner-written `os_info` and `inventory_snapshot` rows: row counts and checksums of the old columns unchanged; old `os_info` rows read `processes_reported_at`, `sockets_reported_at` null, both `*_truncated` false; old snapshots read `sockets_added = sockets_removed = '[]'` (REQ-293 (3)) | PG |
| CHK-M12-109 | APP | Constraint rows: `protocol 'sctp'`, `port 65536`, `port -1`, `comm` of 17 characters, null `comm`, null `started_at`, duplicate PK → each fails with the check / type / not-null / unique SQLSTATE; `user_name` 64 characters OK, 65 fails; deleting an agent cascades both tables (REQ-293 (4)) | PG |
| CHK-M12-110 | CODE | The revision file: `down_revision` = the `m0008` id, `downgrade` body empty or raising (forward-only), no `GRANT` beyond UPDATE and DELETE on the two tables to `bitscan_app`, no other table or index touched, no `system_schedule` change (REQ-293 (5), REQ-310 (3)) | X |
| CHK-M12-111 | APP | Runs through `bitscan-manager db migrate` as `bitscan_migrate` with `SET ROLE bitscan_owner`; the new tables are owned by `bitscan_owner`; a second `migrate` is a no-op (REQ-293 (5)) | PG |
| CHK-M12-112 | APP | `system_schedule` rows and columns identical before and after (REQ-310 (3)) | PG |

## TP-M12-04: heartbeat `server_version` (TASK-265; REQ-294) — `mt/test_heartbeat_server_version_pg.py`, `mt/test_versions_server_version.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-060 | CODE | `sends_server_version` (or the bound name): false for `0.6.0-1`, `0.6.9`, `0.6.99-1`, `0.7.0~pre1-1`, `0.7.0~`, `dev`, `v0.7.0`, `""`; true for `0.7.0`, `0.7.0-1`, `0.7.0+b1`, `0.7.1`, `0.8.0-1`, `1.0.0`, `10.0.0`; `SERVER_VERSION_SINCE == "0.7.0"` | X |
| CHK-M12-061 | CODE | `sends_parallel_jobs` unchanged on its M9 table (0.5.0 boundary) | X |
| CHK-M12-062 | CODE | `bm.__version__` matches the #165 pattern and is ≤ 32 characters | X |
| CHK-M12-120 | APP | Through `POST /api/v1/agent/{id}/heartbeat`: each agent version of CHK-M12-060 → JSON with no `server_version` key (not `null`) or `server_version == bm.__version__`; `max_parallel_jobs` for `0.5.0` and `0.4.9` unchanged (REQ-294 (1)) | PG |
| CHK-M12-121 | APP | The response key set ⊆ the five keys for every version row; no job, command or payload key (REQ-294 (3)) | PG |
| CHK-M12-122 | CODE | OpenAPI: `HeartbeatResponse` has exactly the five properties, `server_version` optional; G6 green after the re-export | X |

## TP-M12-05: inventory decode, limits, property (TASK-271; REQ-295, REQ-296) — `mt/test_inventory_members_decode.py`, `mt/test_inventory_members_property.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-030 | CODE | Decoded state per member: missing → `MISSING`, `null` → `NULL`, object → `PRESENT` with items and `truncated`; the four combinations; different for missing and null (REQ-295 (2)) | X |
| CHK-M12-031 | CODE | Every CHK-M12-051 invalid case through the real gzip decode path → the 422 refusal class (REQ-296 (2)) | X |
| CHK-M12-032 | CODE | Maximal valid values pass (CHK-M12-050 extremes) (REQ-296 (2)) | X |
| CHK-M12-033 | CODE | 5,000 processes and 2,000 sockets pass; 5,001 and 2,001 refused, with `truncated: true` **and** `false`, with one audit entry per refusal of the existing over-limit kind; 5,001 processes with 0 sockets and 2,001 sockets with 0 processes each refused alone (REQ-296 (1)) | X |
| CHK-M12-034 | CODE | Duplicate socket key + inode, duplicate pid → refused; same key with different inode and same pid on two different uploads → accepted (REQ-296 (3)) | X |
| CHK-M12-035 | CODE | The N−1 body fixture (no members) decodes exactly as in 0.6.0: same decoded packages, `os_info`, `list_sha256`, both members `MISSING` (REQ-295 (3)) | X |
| CHK-M12-036 | CODE | The existing caps still hold and now count the members: a body that is ≤ 10 MB gzip but > 64 MB decompressed because of `processes` → refused; `raw` 256 KB cap unchanged | X |
| CHK-M12-037 | CODE | The existing M3 decode suite passes unchanged | X |
| CHK-M12-080 | CODE | Property (hypothesis): random members (valid and mutated: key drops, extra keys, type swaps, bound ±1) → either a decoded value equal to the input or the refusal class, never another exception | X |
| CHK-M12-081 | CODE | Fuzz: random bytes, truncated gzip, a gzip bomb whose payload is a huge `processes.items` → refusal within the 64 MB stream cap, no crash, bounded memory | X |
| CHK-M12-082 | APP | Property on PostgreSQL: a refused upload (any of -031, -033, -034, -081) leaves every row checksum unchanged (no partial import) (REQ-296 (4)) | PG |
| CHK-M12-083 | APP | A refused upload carrying `job_id` moves that inventory job to `failed` (REQ-296 (5)) | PG |

## TP-M12-06: search query and CSV units (TASK-266; REQ-306 to -308) — `mt/test_hostdata_query.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-001 | CODE | `SocketQuery` parses: `port=22`; `port_from=1&port_to=1024`; `port_from=port_to`; `port=0`, `port=65535`; `protocol` tcp/udp; `address` default `any`, `loopback`, `non_loopback`, `0.0.0.0`, `::`, `192.0.2.1`, `2001:db8::1`; `user`; host filters `os`, `tag`, `host`, `agent_id` (same values as M5 `query.py`); `group_by` port/host/absent; `limit` 1 and 500 | X |
| CHK-M12-002 | CODE | Every socket 400 rule of the expected-values table raises the 400 error (one test per rule, incl. `port=65536`, `port=-1`, `port=abc`, `port_from=10` alone, `port_to=10` alone, `port_from=20&port_to=10`, `port=22&port_from=1&port_to=2`, `protocol=sctp`, `address=localhost`, `address=10.0.0.0/8`, `address=fe80::1%eth0`, `group_by=user`, `limit=0`, `limit=501`) (REQ-306 (3)) | X |
| CHK-M12-003 | CODE | `ProcessQuery` parses: `q=ngi`, `q` of 255 characters (bound from M5), `name=nginx`, `user`, `unit`, host filters, `group_by` name/host | X |
| CHK-M12-004 | CODE | Every process 400 rule: `q` with `name`, `q` "" / 1 / 2 characters (3 passes), `group_by=port`, `limit` 0 and 501 (REQ-307 (3)) | X |
| CHK-M12-005 | CODE | Cursor scope: a cursor from the same filters decodes; from other filters, other `group_by`, other route (sockets vs processes), or tampered (one byte) → 400 | X |
| CHK-M12-006 | CODE | Loopback classifier (if pure): `127.0.0.1`, `127.255.255.254`, `::1`, `::ffff:127.0.0.1` loopback; `0.0.0.0`, `::`, `128.0.0.1`, `::2`, `::ffff:10.0.0.1` not | X |
| CHK-M12-007 | CODE | CSV headers equal the row keys in TS §7.5 order for both searches and both group forms; file names `sockets.csv`, `processes.csv` | X |
| CHK-M12-008 | CODE | CSV escaping in **every** column of both row shapes: `=`, `+`, `-`, `@`, `\t`, `\r`, ` =`, `\t+` led cells get `'`; `=cmd|x` (`comm`) and `-x.service` (`systemd_unit`) are the planted cases; a `user_name` `+1` and a header cell; plain cells unchanged; RFC 4180 quoting of `,`, `"`, `\n`; CRLF line ends; no BOM (REQ-308 (1)) | X |
| CHK-M12-009 | CODE | The cap constant is 100,000 and the cap check refuses 100,001 before any byte is produced | X |

## TP-M12-07: hostdata and search repositories as `bitscan_app` (TASK-272, 273; REQ-297, -298, -305 to -307, -313) — `mt/test_hostdata_repo_pg.py`, `mt/test_hostdata_search_repo_pg.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-125 | APP | Socket replace: upload set A, then A − {s1} + {s3} → stored = exactly A − {s1} + {s3}; s2 kept with `first_seen_at` unchanged and `last_seen_at = now2`; s3 `first_seen_at = last_seen_at = now2` (REQ-297 (1), #158) | PG |
| CHK-M12-126 | APP | Process replace: stored = exactly the new set; a pid kept across uploads carries the new values | PG |
| CHK-M12-127 | APP | `set_*_reported(agent, now, truncated)` sets exactly the column pair and nothing else in `os_info` (checksum of the other columns unchanged); `truncated` true then false (REQ-297 (4)) | PG |
| CHK-M12-128 | APP | Stored socket key set read returns `(protocol, address, port)` set, inode collapsed | PG |
| CHK-M12-129 | APP | Latest snapshot with a package change / with a socket change, on the CHK-M12-103 fixture orders (#159) | PG |
| CHK-M12-130 | APP | Host pages: processes by pid, sockets by `(protocol, port, address, inode)`, `limit=2` paging walks every row exactly once; another host's rows never appear | PG |
| CHK-M12-131 | APP | Statement spy: writes only to `agent_listen_socket`, `agent_process` and the four `os_info` columns; all as `bitscan_app` | PG |
| CHK-M12-140 | APP | Socket search, each filter alone and all together, on CHK-M12-101 hosts: exact expected rows; `loopback` = 127/8 + `::1` + `::ffff:127.0.0.0/104`; `non_loopback` includes `0.0.0.0` and `::`; exact address; `user` exact and case-sensitive, null name never matches; port range inclusive; `SO_REUSEPORT` duplicates collapse to one row with the latest `last_seen_at` (REQ-306 (1), #160 (g)) | PG |
| CHK-M12-141 | APP | Socket `group_by=port` → `host_count` = distinct hosts per (protocol, port); `group_by=host` → `socket_count` = distinct socket keys per host; paged with `limit=1` (REQ-306 (2)) | PG |
| CHK-M12-142 | APP | Process search: `q=ngin` finds `nginx` on both hosts and `nginx-worker`; `name=nginx` does not match `nginx-worker`; `user`, `unit`, host filters narrow; AND across all; `group_by=name` host counts, `group_by=host` process counts (REQ-307 (1), (2)) | PG |
| CHK-M12-143 | APP | Never-reported, decommissioned and awaiting-approval hosts never appear in either search (rows planted for them) (#160 (j)) | PG |
| CHK-M12-144 | APP | Keyset order and cursors: pages of `limit=2` concatenated equal the unpaged list in the #160 (h) order, no repeat, no gap, with ties on port and on comm | PG |
| CHK-M12-145 | APP | CSV read: capped count returns 100,001 as "over"; the stream yields the same rows as the JSON query; statement spy: SELECT only, parameters only | PG |
| CHK-M12-146 | APP | `EXPLAIN` of a `q` search on 3 M seeded `agent_process` rows uses `ix_agent_process_comm_trgm` (REQ-307 (5)); times recorded for #166 (not a gate) | PG |

## TP-M12-08: ingest through `PUT /api/v1/agent/{id}/inventory` (TASK-276; REQ-297, REQ-298) — `mt/test_inventory_hostdata_pg.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-065 | CODE | Pure socket diff: added/removed by `(protocol, address, port)`; inode-only change → empty; first report (no previous) → no diff; result lists sorted and shaped `{protocol, address, port}` | X |
| CHK-M12-066 | CODE | Pure per-member plan: (missing, null, present) × (sockets, processes) → the expected action set | X |
| CHK-M12-150 | APP | Present → exactly the uploaded rows; 204; job `completed`; `*_reported_at` = receipt time (REQ-297 (1)) | PG |
| CHK-M12-151 | APP | Present, then null: rows, `*_reported_at`, `*_truncated` checksums unchanged; same for missing (the N−1 body) (REQ-297 (2)) | PG |
| CHK-M12-152 | APP | An agent that only ever sent N−1 bodies: both `*_reported_at` null, no rows (REQ-297 (3)) | PG |
| CHK-M12-153 | APP | `truncated: true` sets the flag; a later `false` clears it; per member independently (REQ-297 (4)) | PG |
| CHK-M12-154 | APP | Fault injected after the process replace (and after the socket replace) → whole upload rolled back: every checksum equals the before state, job not completed (REQ-297 (5)) | PG |
| CHK-M12-155 | APP | Two concurrent uploads for one agent (Barrier, lock probe): the end state is exactly one upload's full set for both tables and the matching `os_info`, never a mix (REQ-297 (6)) | PG |
| CHK-M12-156 | APP | `os_info` replace (any upload, members missing) leaves the four new columns as they were (CHK-M12-335) | PG |
| CHK-M12-160 | APP | Unchanged packages + one new port → exactly one new snapshot: `added = []`, `removed = []`, `sockets_added = [{…}]`, `sockets_removed = []`, current `list_sha256` and `package_count`; same packages and same sockets → no snapshot (REQ-298 (1)) | PG |
| CHK-M12-161 | APP | Packages and sockets both changed → exactly one snapshot with all four lists (REQ-298 (2)) | PG |
| CHK-M12-162 | APP | First socket report (also when packages changed in the same upload) → no socket diff recorded; only the package snapshot if the packages changed (REQ-298 (3), #157 (b)) | PG |
| CHK-M12-163 | APP | Inode-only change → no snapshot; port removed → snapshot with `sockets_removed`; after a null member, the next present member is compared with the stored (last reported) set (REQ-298 (4), #157 (a)) | PG |
| CHK-M12-164 | APP | After a socket-only snapshot the next upload with the same `list_sha256` writes no package snapshot (the `list_sha256` comparison reads the latest snapshot of any kind, #159 (c)) | PG |
| CHK-M12-165 | APP | Retention deletes socket-only snapshots older than 180 days exactly as the others (REQ-298 (6)); never touches `agent_process` or `agent_listen_socket` | PG |
| CHK-M12-166 | APP | The M3 and M6 inventory suites pass except the PD-57 row (CHK-M12-374) | PG |
| CHK-M12-167 | APP | Marker strings uploaded through the route leave no trace in logs, exceptions or audit detail (REQ-313 (3)) | PG |

## TP-M12-09: host views and search service (TASK-278; REQ-298 (5), REQ-305 to -308) — `mt/test_hostdata_read_pg.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-170 | APP | Host process and socket views: items, order, reported times and truncated flags as stored; `added` true exactly for keys in the latest socket-change snapshot's `sockets_added`; `added_since` its `collected_at`; a later package-only snapshot does not clear the marks (REQ-305 (1), #159 (b)) | PG |
| CHK-M12-171 | APP | Never-reported host → times null, `truncated` false, no items, `added_since` null (REQ-305 (2)) | PG |
| CHK-M12-172 | APP | After a socket-only snapshot the host package view still shows the last package change (REQ-298 (5), #159 (a)); the M5 host-detail suite passes | PG |
| CHK-M12-173 | APP | Search and CSV run in one read-only snapshot; CSV rows equal JSON items for the same filters and `group_by` (REQ-308 (2)) | PG |
| CHK-M12-174 | APP | 100,000 rows export; 100,001 → the 400 error before any byte (REQ-308 (3)) | PG |

## TP-M12-10: user API suites (TASK-270, 280; REQ-305 to -309) — `mt/test_hostdata_api_pg.py`, `mt/test_hostdata_search_api_pg.py`, `mt/test_m12_user_contract.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-180 | CODE | OpenAPI holds exactly the six new operations (`GET` only) under `/api/v1/`, each with the viewer marker, the #160/#161 parameters with bounds and the response models; nothing else added (REQ-309 (1), (3)) | X |
| CHK-M12-181 | APP | Between TASK-270 and TASK-280: viewer → 501 `about:blank`; no token / `bsa_` / `bse_` → 401 (auth runs before the 501) | PG |
| CHK-M12-182 | APP | Host routes through the API: items, order, `limit=2` paging, times, flags, `added`; `limit` 0 and 501 → 400 (REQ-305 (1)) | PG |
| CHK-M12-183 | APP | Never-reported host → null and no items (REQ-305 (2)) | PG |
| CHK-M12-184 | APP | Viewer, operator, admin × session and API token → 200 on all six; no token, revoked token, `bsa_`, `bse_` → 401 (REQ-305 (3)) | PG |
| CHK-M12-185 | APP | Unknown UUID and malformed id → 404 on both host routes; tampered cursor → 400 (REQ-305 (4)) | PG |
| CHK-M12-186 | APP | Statement spy on every route: SELECT only (REQ-305 (5), REQ-306 (5)) | PG |
| CHK-M12-190 | APP | Socket search through the API: each filter alone and all together; both group forms; paging (REQ-306 (1), (2) at API level) | PG |
| CHK-M12-191 | APP | Every socket 400 case → 400 with a problem detail; a cursor from other filters → 400 (REQ-306 (3)) | PG |
| CHK-M12-192 | APP | Process search through the API; every process 400 case (REQ-307 (1)–(3)) | PG |
| CHK-M12-193 | APP | CSV routes: `text/csv`, UTF-8 without BOM, CRLF, header, `Content-Disposition: attachment; filename="sockets.csv"` / `"processes.csv"`, escaped planted cells, rows equal JSON; 100,001 → 400 JSON problem, no CSV byte (REQ-308) | PG |
| CHK-M12-194 | APP | `<script>` `comm`, `user_name`, `systemd_unit` returned as JSON strings unchanged (no HTML transformation), CSV escaped only by the formula rule | PG |

## TP-M12-11: M12 security suite (G91; REQ-309, -310, -313) — `mt/test_security_m12.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-215 | CODE | G34 route walk: the six operations listed as viewer routes; no route or parameter disables inventory or runs an ad-hoc command (REQ-309 (2)) | X |
| CHK-M12-216 | CODE | Settings schema walk and route walk: no key or parameter whose name contains `process`, `socket`, `port` or `inventory` that switches collection (REQ-310 (1)) | X |
| CHK-M12-217 | APP | Token groups: `bsu_`/`bsk_` on `PUT /agent/{id}/inventory` → 401; another agent's `bsa_` on it → refused as in M3; `bsa_` on the six user routes → 401 | PG |
| CHK-M12-218 | CODE | Import graph: `bm/api/user/host_inventory.py` and `hostdata_search.py` import no `bm.repositories` module (REQ-313 (2)) | X |
| CHK-M12-219 | CODE | ruff S608 and the `re` ban green on the new modules (REQ-313 (1)) | X |
| CHK-M12-220 | APP | Marker strings in no manager log record across the M12 suites, incl. refused uploads (422 detail and audit detail carry counts or field names, never values) (REQ-313 (3)) | PG |
| CHK-M12-221 | APP | Heartbeat response never carries a job or command key for any version (REQ-294 (3)) | PG |

## TP-M12-12: agent wire (TASK-267; REQ-294 (2), -295, -303 (3)) — `ag/internal/agent/wire/contract_test.go` (extend), `ag/internal/agent/wire/members_test.go`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-230 | CODE | Go decodes and re-encodes every CHK-M12-050 valid fixture to an equal JSON value; item structs carry exactly the TS §6.5 keys | X |
| CHK-M12-231 | CODE | Tri-state encoding: `Absent` → no key in the JSON; `Failed` → `null`; `Present` → `{truncated, items}` with `items: []` (not `null`) when empty; both `Absent` → the bytes of the 0.6.0 body for the same input | X |
| CHK-M12-232 | CODE | Heartbeat decoder (0.7.0): accepts the fixture with `server_version`, without it; refuses `"command"` and any other unknown key; the value is exposed as optional (absent ≠ `""`) (REQ-294 (2), REQ-303 (3)) | X |
| CHK-M12-233 | CODE | N−1 evidence: the v0.6.0 decoder (`git show v0.6.0:agent/internal/agent/wire/decode.go` built in a scratch module, or the recorded behaviour) refuses the `server_version` fixture (REQ-294 (2)) | X |
| CHK-M12-234 | CODE | Item field bounds the agent can produce stay inside the manager bounds (uid uint32, inode ≤ 2^53−1 (the kernel's sock_diag inode is 32-bit), pid int32); a Go value outside a bound is not encodable or is caught by the test | X |

## TP-M12-13: `sock_diag` codec (TASK-268; REQ-299 (1), REQ-301) — `ag/internal/inventory/sockdiag_test.go`, `ag/internal/inventory/testdata/sockdiag/*`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-238 | CODE | `BuildRequests`: exactly four requests; each `nlmsghdr` type `SOCK_DIAG_BY_FAMILY` (20), flags `NLM_F_REQUEST|NLM_F_DUMP`, length = header + `inet_diag_req_v2`; families {AF_INET, AF_INET6} × protocols {TCP: states `1<<10`, UDP: states `1<<7`}; no extension bits; sequence numbers distinct | X |
| CHK-M12-239 | CODE | Parse recorded replies (built in-test from kernel struct layouts, and replies recorded from this host's kernel in `testdata`): v4 TCP listener, v6 TCP listener, v4 and v6 UDP, port in network byte order, uid and inode from `inet_diag_msg`; v4-mapped v6 address text; wildcard `0.0.0.0` and `::` text | X |
| CHK-M12-240 | CODE | Multi-message reads: several `inet_diag_msg` in one buffer; a dump split across two buffers; `NLMSG_DONE` ends it (`done = true`); trailing bytes after `DONE` ignored or refused as specified | X |
| CHK-M12-241 | CODE | `NLMSG_ERROR` with errno (e.g. `EPERM`, `ENOENT`) → an error that `errors.Is` the errno (wrapped); error with errno 0 (ACK) handled | X |
| CHK-M12-242 | CODE | Malformed: `nlmsg_len` < 16, > remaining, not 4-aligned, payload shorter than `inet_diag_msg`, unknown family, empty buffer → an error, no panic, **no items** from that message | X |
| CHK-M12-243 | CODE | Filter: UDP with port 0 dropped; TCP non-LISTEN state in a reply dropped (defensive); IPv6 link-local with scope → address text without zone (#162 (d)) | X |
| CHK-M12-244 | CODE | `Select`: 2,000 → all, `false`; 2,001 → the first 2,000 in #163 (e) order, `true`; order `tcp` < `udp`, port numeric (`9` before `10`), IPv4 before IPv6, address by bytes (`10.0.0.2` before `10.0.0.10`), then inode; ties on (protocol, port, address) ordered by inode; input order does not change the output (shuffled inputs) (REQ-301 (1), (2)) | X |
| CHK-M12-086 | CODE | Go fuzz `FuzzParseReplies` (seed corpus = the testdata files), ≥ 60 s locally and in CI's fuzz budget: no panic; a message that fails validation never yields items | X |

## TP-M12-14: netlink transport (TASK-274; REQ-299 (2)–(5), REQ-304) — `ag/internal/inventory/sockdiag_linux_test.go`, `ag/test/netns/netns_test.sh`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-248 | APP | The test creates a TCP listener on `127.0.0.1:0`, a TCP listener on `[::]:0`, a bound UDP socket on `127.0.0.1:0` and a connected TCP client; `DumpSockets(ctx)` lists the first three with the test's uid and each socket's own inode (from `/proc/self/fd` → `socket:[N]`), the client's local port is not listed (REQ-299 (2)) | X |
| CHK-M12-249 | APP | A context already cancelled or with a 1 ms deadline → returns a wrapped context/timeout error, does not hang (bounded by the test's own 5 s); the socket is closed (fd count before = after) | X |
| CHK-M12-250 | APP | Run as an unprivileged uid (`setpriv --reuid 65534 --clear-groups` or `systemd-run -p User=nobody`), no capabilities: collection succeeds | R |
| CHK-M12-251 | APP | Host namespace only: a listener created inside `unshare -n` (with `lo` up) is absent from the dump taken in the host namespace, while a host listener created at the same time is present (REQ-299 (3)) | R |
| CHK-M12-252 | CODE | Static: in non-test files under `ag/internal/inventory` the only socket-creating call is one `unix.Socket(unix.AF_NETLINK, …, unix.NETLINK_SOCK_DIAG)` in `sockdiag_linux.go`; no `Bind`, `Listen`, `Connect`, `net.Dial*`, `net.Listen*`, `os/exec`, `syscall.Socket` (AST walk, not grep) (REQ-299 (4), REQ-304 (2)) | X |
| CHK-M12-253 | CODE | golangci-lint green; `agent/.golangci.yml` has exactly one new exclusion: `path: ^internal/inventory/sockdiag_linux\.go$`, `linters: [forbidigo]`, text matching `unix.Socket` only, with the PD-52 comment; `Bind`/`Listen` stay forbidden in that file; non-Linux build of the package compiles (`GOOS=windows go vet`) and the stub returns `errors.ErrUnsupported` | X |
| CHK-M12-254 | APP | Under the shipped unit's properties (`systemd-run` with the `bitscan-agent.service` sandbox properties, `User=bitscan`), collection succeeds (REQ-299 (5)) | VM |
| CHK-M12-255 | CODE | `deploy/systemd/bitscan-agent.service` byte-unchanged against v0.6.0 (`check_units_verbatim.py`) (REQ-304 (3)) | X |

## TP-M12-15: process collector (TASK-269; REQ-300 (1), (2), REQ-301) — `ag/internal/inventory/procs_test.go`, `ag/internal/inventory/cgroupunit_test.go`, `ag/internal/inventory/testdata/proc/*`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-258 | CODE | Fixture `fstest.MapFS` tree (pids 1, 2, 3 (ppid 2), 57 (ppid 2), 400, 401, 9000; `stat` with `btime`; `self/auxv` with `AT_CLKTCK` 100 and a variant with 250 and one without type 17): the expected items exactly (pid, ppid, uid, comm, started_at, systemd_unit), pid order; pid 2 and its children excluded, pid 1 kept with ppid 0 (REQ-300 (1)) | X |
| CHK-M12-259 | CODE | `comm` edge cases: `a) (b`, `x (y) z`, spaces, `)` last, 15 bytes, invalid UTF-8 bytes → U+FFFD, multibyte characters cut to ≤ 16 characters never inside a character; `ppid` and `starttime` read from the fields **after** the last `)` (#163 (a)) | X |
| CHK-M12-260 | CODE | `uid` is the first `Uid:` value when real ≠ effective (`Uid: 1000 0 0 0`) (#163 (c)) | X |
| CHK-M12-261 | CODE | `started_at` = `btime + starttime/CLK_TCK`, UTC, whole seconds, RFC 3339 (`Z` or `+00:00`); with tick 250; fallback 100 when auxv lacks type 17 or is unreadable (#163 (b)) | X |
| CHK-M12-262 | CODE | Vanished pid (`fs.ErrNotExist` on any of the three files, and `ESRCH`) skipped, others kept; any other error (e.g. `EACCES`, a malformed `stat`) fails the whole source with a wrapped error (#163 (f)) | X |
| CHK-M12-263 | CODE | Recording filesystem: over the fixture and over a 6,000-pid tree, the set of paths opened ⊆ `.`, `stat`, `self/auxv`, `<pid>/stat`, `<pid>/status`, `<pid>/cgroup`; a test-local planted read of `<pid>/cmdline` through the same wrapper turns it red (REQ-300 (2)) | X |
| CHK-M12-264 | CODE | Truncation: exactly 5,000 user processes → `false`; 5,001 → pids 1st…5,000th ascending, `true` (kernel threads not counted); `ctx` cancelled between pids → wrapped `context.Canceled` (REQ-301) | X |
| CHK-M12-265 | CODE | `UnitFromCgroup`: every #164 example, `0::/` → null, a 256-byte unit → null, a 255-byte unit kept, a v1-only file using `name=systemd:`, a mixed v1+v2 file preferring `0::`, trailing newline, empty content → null, `foo.service.d` not a unit, `.slice` ignored | X |
| CHK-M12-266 | APP | On the real `/proc` of this host (`os.DirFS("/proc")`): pid 1 present, the test's own pid present with its `comm`, no item with pid 2 or ppid 2, every `comm` non-empty, every `started_at` ≤ now | X |
| CHK-M12-087 | CODE | Fuzz the `stat`, `status`, `cgroup` parsers on random content: no panic; invalid input gives an error or null, never a wrong pid | X |

## TP-M12-16: agent body and sources (TASK-275; REQ-299 to -302) — `ag/internal/inventory/hostdata_test.go`, `users_test.go`, `body_test.go`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-268 | CODE | Failing socket source → `listen_sockets: null`, `raw.errors.listen_sockets` a short class without paths, `processes` valid; reverse; both failing → both null, packages uploaded (REQ-302 (1)) | X |
| CHK-M12-269 | CODE | passwd fixture: uid → name; unknown uid → null; a 65-byte name → null; invalid UTF-8 → null; NSS not consulted | X |
| CHK-M12-270 | CODE | Gate closed → body byte-identical to the 0.6.0 body for the same input (golden produced from v0.6.0's `BuildBody`); gate open → both members present | X |
| CHK-M12-271 | CODE | `ctx` cancellation during collection → wrapped error, no body built (REQ-302 (4)) | X |

## TP-M12-17: agent gate, loops, canary and static guards (TASK-277; REQ-300 (3), (4), REQ-302, REQ-303, REQ-304) — `ag/internal/agent/loops/servergate_test.go`, `ag/internal/agent/loops/inventory_canary_linux_test.go`, `ag/internal/inventory/static_test.go`, `ag/internal/boundary_test.go`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-272 | CODE | Gate comparison: `0.7.0`, `0.7.0-1`, `0.7.0~pre1`, `0.7.0rc1`, `0.7.1`, `1.0.0`, `0.10.0` open; `0.6.9`, `0.6.99`, `banana`, `""`, `0.7`, `v0.7.0`, `-1.0.0`, absent closed (#165 (b)) | X |
| CHK-M12-273 | APP | Fake manager: no heartbeat yet → upload without both keys; answer `0.7.0` → keys present; `0.6.9` or no key → keys missing; an answer with `server_version` `banana` (breaks the #165 pattern) is refused whole as a contract violation and the previous gate state is kept (lead decision 2026-12-10; #165 (b) "unparseable = closed" applies to the TASK-277 comparison only, CHK-M12-272); `0.7.0` then an answer without the key → missing again; a failed heartbeat keeps the last successful answer's state; nothing collected while closed (fake sources count calls) (REQ-303 (1)) | X |
| CHK-M12-274 | APP | **Canary run** on Linux: the child (`/bin/sleep`-like helper, `comm` checked) started with the canary in `argv[1..]` and in the environment; a full inventory run with the gate open against the fake manager using the real sources and a temp state directory and spool; the canary (raw, base64, hex) is absent from the gzip-decoded upload body, every file under the state directory and spool, and the agent log; the child's pid and `comm` are present in `processes` (REQ-300 (3); TS §8.3 L1537) | X |
| CHK-M12-275 | APP | The dpkg-triggered (unscheduled) upload carries both members with the gate open (REQ-302 (2)) | X |
| CHK-M12-276 | CODE | `agent.yaml` with `collect_processes: false`, `collect_sockets: false`, `inventory: {processes: false}` each refuses start-up; no env var or flag named for either source exists (AST/flag walk) (REQ-302 (3), REQ-310 (2)) | X |
| CHK-M12-277 | CODE | Static: no non-test `.go` file under `ag/internal/inventory` or `ag/internal/agent` contains the whole words `\bcmdline\b` or `\benviron\b` (lead decision 2026-12-10: whole-word match, so the M4 comment "environment" at `internal/inventory/command.go:54` does not count; the recording filesystem CHK-M12-263 and the canary CHK-M12-274 stay the real proof) (REQ-300 (4)) | X |
| CHK-M12-278 | CODE | `TestImportBoundary` and `TestNoOtherJobSourceStatic` green; the boundary test's comment and message rewritten under PD-57 only, rules unchanged (diff of rule lines empty) (REQ-304 (1)) | X |
| CHK-M12-279 | CODE | Agent log of a run with a failing source holds the error class only; no process or socket list, no marker string (REQ-313 (3)) | X |

## TP-M12-20: web (tester-m12w batches; REQ-311, REQ-312) — `wb/components/ReportedNotice.test.tsx`, `wb/screens/{HostProcesses,HostSockets,SocketSearch,ProcessSearch}.test.tsx`, `wb/app/router.test.ts`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-280 | APP | `ReportedNotice`: reported time shown; null → "Not reported by this agent version"; truncated notice when true; plain text | X |
| CHK-M12-281 | APP | Processes tab: rows, paging (next cursor), reported time, null text (no empty table), truncated notice (REQ-311 (1)) | X |
| CHK-M12-282 | APP | Ports tab: the same, plus the added mark on exactly the `added: true` rows (REQ-311 (1)) | X |
| CHK-M12-283 | APP | `<script>` in `comm`, `user_name`, `systemd_unit` rendered as text (no element created) (REQ-311 (2)) | X |
| CHK-M12-284 | APP | Existing HostDetail tests pass (REQ-311 (3)) | X |
| CHK-M12-285 | APP | Ports mode: every control builds the expected query; group views; paging; CSV calls `.csv` with the current filters through the generated client; a 400 shows its problem detail (REQ-312 (1)) | X |
| CHK-M12-286 | APP | Processes mode: the same (REQ-312 (1)) | X |
| CHK-M12-287 | APP | Plain-text rendering of every stored field in both modes (REQ-312 (2)) | X |
| CHK-M12-288 | APP | Mode switch and `#/search/ports`, `#/search/processes`; malformed hashes fall back; PackageSearch and router tests unchanged and green (REQ-312 (3)) | X |
| CHK-M12-289 | CODE | `npm run lint`, `npm run typecheck`; G16 regeneration with no diff (TASK-279) | X |

## TP-M12-18, -19: nightly and compatibility (tester-m12e; REQ-299, -300, -305 to -307, -314) — `e2e/m11/nightly.py`, `e2e/m11/compat.py`

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-300 | APP | After the first inventory on both guests, `GET /agents/{id}/sockets` lists `sshd`'s port 22 as `tcp` with `user_name` `root` | CI, VM |
| CHK-M12-301 | APP | `/processes/search?name=sshd` finds both guests; `/sockets/search?port=22` finds both | CI, VM |
| CHK-M12-302 | APP | A canary process on each guest is absent from every API answer (both host routes, both searches, both CSVs) and from every file under `/var/lib/bitscan-agent` | CI, VM |
| CHK-M12-303 | APP | `compat-a` (manager 0.7.0, agent 0.6.0-1): heartbeat answer without `server_version`; inventory 204; `GET /agents/{id}/sockets` and `/processes` `reported_at: null`; no rows in either table; host absent from both searches | CI |
| CHK-M12-304 | APP | `compat-b` (agent 0.7.0-1, manager 0.6.0): heartbeat and every inventory upload 204 (no 422); the inventory job `completed`; no member in any body (capture) | CI |
| CHK-M12-305 | APP | N with N: members sent and stored after the first heartbeat answer; the first report writes no socket snapshot | CI |
| CHK-M12-306 | CODE | `dpkg-parsechangelog -S Version` → `0.7.0-1`; `pyproject.toml` and `__version__` → `0.7.0` (REQ-314 (3)) | X |

## TP-M12-21: docs walks (TASK-285, 286; REQ-315)

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-307 | APP | Each new README section (what is and is not collected, limits and truncation, host tabs, both searches and CSV, the accepted viewer risk) followed against a running manager; every step behaves as written (REQ-315 (1)) | PG |
| CHK-M12-308 | APP | Runbook 0.7.0 compatibility lines and upgrade order (manager first) followed; the rollback note matches §4 of the breakdown | PG |
| CHK-M12-309 | CODE | No token, password or process note in README, runbooks or changelog (REQ-315 (2)) | X |

## TP-M12-22: gate rows

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-310 | CODE | G1–G4: `ruff check manager`, `ruff format --check manager`, `mypy --strict manager`, `pip install --require-hashes` | X |
| CHK-M12-311 | APP | G5: services line coverage ≥ 85 % on the full run (exact figure, two decimals) | PG |
| CHK-M12-312 | CODE | G6: OpenAPI export byte-identical (end of W1, W2, W5) | X |
| CHK-M12-313 | CODE | G16: web client regenerated with no diff (from TASK-279) | X |
| CHK-M12-314 | CODE | G7–G11 from `agent/`: `gofmt -l .` empty, `golangci-lint run ./...`, `go vet ./...`, `go test ./...` (and `-race` on Linux), `CGO_ENABLED=0 go build ./...`, `go mod verify` | X |
| CHK-M12-315 | CODE | G17 and unit verbatim checks: `bitscan-agent.service` unchanged | X |
| CHK-M12-316 | APP | G18: full manager suite, `CI=true`, `-n auto`, 0 skipped; totals | PG |
| CHK-M12-317 | APP | G37–G40 re-run for the changelog change | PG, CI |
| CHK-M12-318 | APP | #166 measurement (not a gate): 3 M `agent_process` and 500,000 `agent_listen_socket` rows; `q` process search, `port` search, both group forms; times and `EXPLAIN` recorded | PG |

## PD-57: earlier checks replaced by requirement — recorded in `report.md` (old id → new id)

| Check | Type | What | Where |
| --- | --- | --- | --- |
| CHK-M12-374 | APP | M3 "no snapshot when `list_sha256` is unchanged" rewritten: holds only when the socket key set is also unchanged (→ CHK-M12-160) | PG |
| CHK-M12-375 | CODE | Agent body tests calling `BuildBody(info, pkgs)` moved to the new signature; every assertion kept (→ CHK-M12-270) | X |
| CHK-M12-376 | CODE | `TestImportBoundary` comment and message reworded; rules unchanged (→ CHK-M12-278) | X |
| CHK-M12-377 | CODE | Contract fixtures that used `processes`, `listen_sockets` or `server_version` as the unknown-key example replaced by another unknown key (→ CHK-M12-054) | X |

## Mutation table (CHK-M12-320 to -373, `work/tasks.md`; plus tester extras)

Every row of `work/tasks.md` "M12 mutation table" is planted by the tester of its target task in a throwaway copy and must turn the named gate red; the check expected to go red is named here and in the task report.

| CHK | Plant | Red in (check) | Target |
| --- | --- | --- | --- |
| CHK-M12-320 | collector also opens `<pid>/cmdline` | CHK-M12-263, -274, -277 | TASK-269 |
| CHK-M12-321 | `environ` read, first value put in `comm` | CHK-M12-263, -274, -277 | TASK-269 |
| CHK-M12-322 | kernel threads not excluded | CHK-M12-258, -266 | TASK-269 |
| CHK-M12-323 | truncation keeps the last 5,000 by pid | CHK-M12-264 | TASK-269 |
| CHK-M12-324 | `truncated` always false | CHK-M12-244, -264, -153 | TASK-268, 269 |
| CHK-M12-325 | failed source sends `[]` instead of `null` | CHK-M12-268, -151 | TASK-275 |
| CHK-M12-326 | agent sends members with no gate | CHK-M12-273, -270, -304 | TASK-277 |
| CHK-M12-327 | manager sends `server_version` to 0.6.0 agents | CHK-M12-120, -303 | TASK-265 |
| CHK-M12-328 | a null member deletes the host's rows | CHK-M12-151 | TASK-276 |
| CHK-M12-329 | a missing member resets `*_reported_at` | CHK-M12-151 | TASK-276 |
| CHK-M12-330 | no snapshot when `list_sha256` unchanged and a port added | CHK-M12-160 | TASK-276 |
| CHK-M12-331 | socket replace resets `first_seen_at` | CHK-M12-125 | TASK-272 |
| CHK-M12-332 | manager accepts 5,001 processes when `truncated` is true | CHK-M12-033, -184 | TASK-271 |
| CHK-M12-333 | collector also dumps another netns | CHK-M12-251 | TASK-274 |
| CHK-M12-334 | canary in a child's arguments reaches the upload | CHK-M12-274 | TASK-277 |
| CHK-M12-335 | `os_info` replace resets the four new columns | CHK-M12-156 | TASK-276 |
| CHK-M12-336 | host routes on `operator` | CHK-M12-184 | TASK-270 |
| CHK-M12-337 | host routes accept `bsa_` | CHK-M12-184, -217 | TASK-270 |
| CHK-M12-338 | socket CSV without `escape_cell` | CHK-M12-008, -193 | TASK-266 |
| CHK-M12-339 | `q` with 2 characters accepted | CHK-M12-004 | TASK-266 |
| CHK-M12-340 | f-string SQL in `hostdata_search.py` | CHK-M12-219, G1 | TASK-273 |
| CHK-M12-341 | f-string SQL in `hostdata.py` | CHK-M12-219, G1 | TASK-272 |
| CHK-M12-342 | `loopback` misses `::1` | CHK-M12-140 | TASK-273 |
| CHK-M12-343 | never-reported hosts in search | CHK-M12-143 | TASK-273 |
| CHK-M12-344 | package view shows socket-only snapshot's empty lists | CHK-M12-172 | TASK-278 |
| CHK-M12-345 | `PATCH /settings` key `collect_processes` / `POST /agents/{id}/processes/kill` | CHK-M12-215, -216 | TASK-270 |
| CHK-M12-346 | upload logs the process list at debug | CHK-M12-167, -220 | TASK-276 |
| CHK-M12-347 | a route module imports a repository | CHK-M12-218 | TASK-280 |
| CHK-M12-350 | a second `unix.Socket` (AF_INET) in `ag/internal/inventory` | golangci-lint, CHK-M12-252 | TASK-274 |
| CHK-M12-351 | `unix.Bind` on the netlink socket | golangci-lint, CHK-M12-252 | TASK-274 |
| CHK-M12-352 | agent config key `collect_processes` accepted | CHK-M12-276 | TASK-277 |
| CHK-M12-360 | `dangerouslySetInnerHTML` for `comm` | G12, CHK-M12-283 | TASK-281 |
| CHK-M12-361 | `fetch(` in `SocketSearch.tsx` | G12 | TASK-282 |
| CHK-M12-362 | "Not reported" shown as an empty table | CHK-M12-281 | TASK-281 |
| CHK-M12-363 | added marks missing | CHK-M12-282 | TASK-281 |
| CHK-M12-370 | `compat-a` manager sends `server_version` to 0.6.0 | CHK-M12-303 | harness |
| CHK-M12-371 | `compat-b` agent `.deb` with the gate removed | CHK-M12-304 | harness |
| CHK-M12-372 | a FAIL row in the M12 nightly rows | G95 | TASK-285 |
| CHK-M12-373 | an expected M12 row removed | G95 | TASK-285 |

Tester extras (boundaries the acceptance criteria name, full-rigor tasks):

| CHK | Plant | Red in | Target |
| --- | --- | --- | --- |
| CHK-M12-380 | `import re` in a new M12 module | G1 | TASK-266 to 280 |
| CHK-M12-381 | an untested function in `bm/services/inventory/hostdata.py` sized from the clean report | G5 | TASK-276 |
| CHK-M12-382 | a TASK-280 parameter added without re-export | G6 | TASK-280 |
| CHK-M12-383 | a throwaway migration with `uid INTEGER` | G19 (CHK-M12-105) | TASK-264 |
| CHK-M12-384 | `comm` taken up to the **first** `)` | CHK-M12-259 | TASK-269 |
| CHK-M12-385 | `uid` from the effective (second) value | CHK-M12-260 | TASK-269 |
| CHK-M12-386 | kernel-thread rule on pid 2 only (children kept) | CHK-M12-258 | TASK-269 |
| CHK-M12-387 | `UnitFromCgroup` takes the **first** `.service` segment | CHK-M12-265 | TASK-269 |
| CHK-M12-388 | vanished pid fails the source | CHK-M12-262 | TASK-269 |
| CHK-M12-389 | UDP port 0 kept | CHK-M12-243 | TASK-268 |
| CHK-M12-390 | parser returns items decoded before a malformed message in the same reply as valid | CHK-M12-242, -086 | TASK-268 |
| CHK-M12-391 | `Select` orders address text lexically (`10.0.0.10` before `10.0.0.2`) / IPv6 before IPv4 / ignores inode ties | CHK-M12-244 | TASK-268 |
| CHK-M12-392 | `Absent` member encoded as `null` | CHK-M12-231, -270 | TASK-267 |
| CHK-M12-393 | heartbeat decoder accepts any unknown key | CHK-M12-232 | TASK-267 |
| CHK-M12-394 | `sends_server_version` with `>` instead of `>=` | CHK-M12-060, -120 | TASK-265 |
| CHK-M12-395 | `uid` bound 2^31−1 / `inode` bound 2^63−1 (old #162 (b)) or unbounded / `port` 0 refused | CHK-M12-050, -051 | TASK-265 |
| CHK-M12-396 | naive `started_at` accepted | CHK-M12-051 | TASK-265 |
| CHK-M12-397 | a member without `truncated` accepted (default false) | CHK-M12-051 | TASK-265 |
| CHK-M12-398 | `port_from > port_to` accepted / one-sided range accepted | CHK-M12-002 | TASK-266 |
| CHK-M12-399 | `loopback` classifier misses `::ffff:127.0.0.1` | CHK-M12-006 | TASK-266 |
| CHK-M12-400 | `m0009` grants DELETE on `agent_process` to `bitscan_retention` / UPDATE on `inventory_snapshot` to `bitscan_app` | CHK-M12-106, -107 | TASK-264 |
| CHK-M12-401 | `m0009` new column default `true` for `sockets_truncated` | CHK-M12-105, -108 | TASK-264 |

## Coverage matrix (acceptance criterion → checks)

| REQ | Criteria → checks |
| --- | --- |
| REQ-293 | (1) -105; (2) -106, -107; (3) -108; (4) -109; (5) -110, -111 |
| REQ-294 | (1) -060, -120; (2) -053, -232, -233; (3) -121, -122, -221 |
| REQ-295 | (1) -050, -051, -230; (2) -030, -052; (3) -035 |
| REQ-296 | (1) -033, -056; (2) -031, -032; (3) -034, -055; (4) -080, -081, -082; (5) -083 |
| REQ-297 | (1) -125, -126, -150; (2) -151; (3) -152; (4) -127, -153; (5) -154; (6) -155 |
| REQ-298 | (1) -160; (2) -161; (3) -162; (4) -163; (5) -172; (6) -165 |
| REQ-299 | (1) -238 to -243, -086; (2) -248; (3) -251; (4) -252, -253; (5) -254 |
| REQ-300 | (1) -258 to -262, -265; (2) -263; (3) -274, -302; (4) -277 |
| REQ-301 | (1) -244, -264; (2) -244 |
| REQ-302 | (1) -268; (2) -275; (3) -276; (4) -271 |
| REQ-303 | (1) -272, -273; (2) -304; (3) -232 |
| REQ-304 | (1) -278; (2) -252; (3) -255, -315 |
| REQ-305 | (1) -170, -182; (2) -171, -183; (3) -184; (4) -185; (5) -186 |
| REQ-306 | (1) -140, -190; (2) -141; (3) -002, -191; (4) -184; (5) -186, -219 |
| REQ-307 | (1) -142, -192; (2) -142; (3) -004, -192; (4) -184; (5) -146 |
| REQ-308 | (1) -008; (2) -173, -193; (3) -174, -193 |
| REQ-309 | (1) -180, -312, -313; (2) -215; (3) -180 |
| REQ-310 | (1) -216; (2) -276; (3) -112 |
| REQ-311 | (1) -280 to -282; (2) -283; (3) -284 |
| REQ-312 | (1) -285, -286; (2) -287; (3) -288 |
| REQ-313 | (1) -219; (2) -218; (3) -167, -220, -279 |
| REQ-314 | (1) -303 to -305; (2) -370, -371; (3) -306 |
| REQ-315 | (1) -307, -308; (2) -309 |
| REQ-316 | (1) G88–G95 rows; (2) mutation table; (3) -311 |

## Questions

None at drafting. Anything the spec leaves open that a check meets is recorded, not asserted, and sent to `main`.

## Not run in M12 (with the milestone)

Load tests (deferred by the user); the TS §7.5 "under 1 s" target as a gate (#166: measured once, CHK-M12-318); Debian 12 and arm64 (not supported, decisions 2026-10-24). PostgreSQL rows need a Docker daemon (none in the session at drafting: they run in WSL or CI, or are NOT RUN with that reason until one is available). A row refused by a safety check is NOT RUN with its reason and its lower-level cover, and goes to the user.
