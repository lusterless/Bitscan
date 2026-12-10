# M12 test report

Phase report for M12 (process and socket inventory, release 0.7.0). The lead folds in each section unchanged from the tester's per-task report `work/reports/<id>-test.md`, which is the source (the harness refuses this write from the tester sub-agent, decision 2026-10-20).

| Report | Verdict line | Source |
| --- | --- | --- |
| TASK-266 | TASK-266 TEST: PASS | `work/reports/TASK-266-test.md` |
| TASK-264 | TASK-264 TEST: PASS | `work/reports/TASK-264-test.md` |
| TASK-265 | TASK-265 TEST: PASS (README walk red by requirement until TASK-286) | `work/reports/TASK-265-test.md` |
| TASK-267 | TASK-267 TEST: PASS | `work/reports/TASK-267-test.md` |
| TASK-268 | TASK-268 TEST: PASS | `work/reports/TASK-268-test.md` |
| TASK-269 | TASK-269 TEST: PASS (empty-comm question open, affects TASK-275) | `work/reports/TASK-269-test.md` |
<!-- index end -->

## TASK-266 (socket and process search parsing and CSV, pure)

### Report rows (for tests/m12/report.md)

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-001 | `CI=true python -m pytest -q tests/test_hostdata_query.py` | PASS | default `any`; exact ports 0/22/65535/`00080`; ranges; both protocols; three modes and six exact addresses (same INET value); host filters incl. upper-case `agent_id`; both `group_by` |
| CHK-M12-002 | same | PASS | 37 socket 400 cases, each naming exactly the expected parameters; the refusal carries no value |
| CHK-M12-003 | same | PASS | `q`, `name`, `user`, `unit`, host filters, both `group_by`; bounds 16 / 64 / 255 accepted |
| CHK-M12-004 | same | PASS | 14 process 400 cases (`q` 0/1/2 chars, `q`+`name`, `group_by=port`, 17-char `q`/`name` per #83 (h)) |
| CHK-M12-005 | same | PASS | same filters decode; 12 other filters, 6 distinct scopes, one-byte tamper → `Problem` 400 |
| CHK-M12-006 | same | PASS | 127/8, ::1/128, ::ffff:127.0.0.0/104; 10 addresses classified |
| CHK-M12-007 | same | PASS | headers in TS §7.5 / #160 (f) order; `sockets.csv`, `processes.csv` |
| CHK-M12-008 | same | PASS | 9 triggers × every text column, group rows, header cell, planted `=cmd|x` / `-x.service`, RFC 4180, CRLF, no BOM |
| CHK-M12-009 | same | PASS | `CSV_MAX_ROWS == 100_000` |
| run | same | PASS | 185/185 passed, 0 failed, 0 errors, 0 skipped; module coverage 100.00 % |
| affected | `pytest tests/test_csv_export.py tests/test_package_query.py tests/test_hostdata_query.py` | PASS | 499/499 passed, 0 failed, 0 errors, 0 skipped |
| G1–G3 | ruff check, ruff format --check, `mypy --strict --config-file manager/pyproject.toml manager` | PASS | clean |
| CHK-M12-338 | plant: no `escape_cell` | red | 76 failed |
| CHK-M12-339 | plant: `q` min 2 | red | 1 failed (`test_process_400_rules[params3-names3]`) |
| CHK-M12-398 | plants: reversed range; one-sided range | red | 1 failed; 2 failed |
| CHK-M12-399 | plant: mapped loopback dropped | red | 10 failed |
| CHK-M12-380 | plant: `import re` | red | ruff TID251, exit 1 |

## TASK-264 (migration m0009)

### Report rows (for tests/m12/report.md)

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-105 | `CI=true pytest tests/test_schema_diff.py tests/test_m0009_pg.py` | PASS | G19 2/2; six columns appended after `collected_at` in spec order with types, nullability and defaults; PKs, FKs ON DELETE CASCADE, two checks, `ix_agent_listen_socket_port (port, protocol)` btree, `ix_agent_process_comm_trgm` GIN trigram |
| CHK-M12-106 | same | PASS | `bitscan_app` SELECT/INSERT/UPDATE/DELETE OK on both tables; UPDATE `inventory_snapshot` (both columns), DELETE `os_info`/`inventory_snapshot`, TRUNCATE, ALTER → 42501; UPDATE on the four new `os_info` columns OK; ACL set exact |
| CHK-M12-107 | same | PASS | `bitscan_retention` SELECT OK, DELETE and UPDATE → 42501 on both tables; DELETE `inventory_snapshot` still OK |
| CHK-M12-108 | same (`fresh_pg_server`, `migrate_to m0008`, then `db migrate`) | PASS | old-column checksums of 3 `os_info` and 6 snapshot rows equal; `reported_at` null, `truncated` false, `sockets_*` `[]` |
| CHK-M12-109 | same | PASS | 13 refusals (23514 ×3, 22P02, 22001 ×5, 23502 ×4… per case), 22003 for pid 2^31; maximal values fit; duplicate PK 23505; cascade as owner |
| CHK-M12-110 | same | PASS | `revision m0009`, `down_revision m0008`, `downgrade` only raises; only the two GRANTs; targets exactly `os_info`, `inventory_snapshot`, the two tables; no DROP/REVOKE/INSERT/DELETE/TRUNCATE/`system_schedule` |
| CHK-M12-111 | same | PASS | real `bitscan-manager db migrate` exit 0; `alembic_version` m0009; tables owned by `bitscan_owner`; second migrate a no-op |
| CHK-M12-112 | same | PASS | `system_schedule` rows and columns equal before and after |
| run | `pytest tests/test_m0009_pg.py` | PASS | 33/33 passed, 0 failed, 0 errors, 0 skipped |
| affected | `pytest -n 4` (9 files above) | PASS | 196/196 passed after PD-57 updates (first run 186/196: 2 PD-57, 1 frozen-folder, 7 pre-existing order defects) |
| PD-57 | `test_grants.py` matrix; `test_security_m11.py` frozen folder | updated | CHK-M1-130..137 matrix → CHK-M12-106; CHK-M11-245 → allows m0009, covered by CHK-M12-110 |
| CHK-M12-383 | plant `uid INTEGER` | red | 3 failed incl. G19 |
| CHK-M12-400 | plants: retention DELETE; app UPDATE snapshot | red | 5 failed each |
| CHK-M12-401 | plant `sockets_truncated DEFAULT true` | red | 3 failed |
| CHK-M12-402 | plant column order swapped (extra) | red | 2 failed |
| CHK-M12-403 | plant UPDATE on one table only (extra) | red | 5 failed |

## TASK-265 (agent-route contract and heartbeat server_version)

### Report rows (for tests/m12/report.md)

| Check | Command | Result | Evidence |
| --- | --- | --- | --- |
| CHK-M12-050 | `pytest tests/test_contract_agent.py tests/test_m12_contract.py` | PASS | 5 valid member bodies accepted by model and schema (bounds: uid 2^32−1, inode 2^53−1, pid 2^31−1, port 0 UDP, 16-char multibyte `comm`, 64-char names, 255-char unit) |
| CHK-M12-051 | same | PASS | 46 invalid member bodies refused by model and schema (lone surrogate: model-only `schema_gap`) |
| CHK-M12-052 | `pytest tests/test_m12_contract.py` | PASS | 9 combinations of missing/null/present kept apart via `model_fields_set` |
| CHK-M12-053 | `pytest tests/test_contract_agent.py` | PASS | 2 valid, 7 invalid heartbeat responses; exported `server_version` string-only, pattern, max 32 |
| CHK-M12-054 | manifest diff | PASS | 286 → 346 entries, insertions only; no earlier fixture used the new keys as its unknown-key example |
| CHK-M12-055 | — | NOT RUN | duplicate-key fixtures held for TASK-271 (decoder scope) |
| CHK-M12-056 | `pytest tests/test_m12_contract.py` | PASS | 5,000 / 2,000 accepted, 5,001 / 2,001 refused at the model, with `truncated` true and false |
| CHK-M12-060 | `pytest tests/test_versions_server_version.py` | PASS | 12 older/non-numeric versions false, 8 newer true; agrees with `dpkg --compare-versions` |
| CHK-M12-061 | same | PASS | `sends_parallel_jobs` 0.5.0 table unchanged |
| CHK-M12-062 | same | PASS | `__version__` (0.6.0) matches the #165 pattern, ≤ 32 |
| CHK-M12-120 | `pytest tests/test_heartbeat_server_version_pg.py` | PASS | 8 versions through the route: key absent (not null) below 0.7.0, `== __version__` from 0.7.0; downgrade drops it next beat |
| CHK-M12-121 | same | PASS | key set ⊆ the five; no job/command word |
| CHK-M12-122 | export twice + `cmp`; OpenAPI rows | PASS | byte-identical; HEAD diff 212+/0− |
| G30 (Go half) | `go test -count=1 ./internal/agent/wire/` | FAIL (TASK-267) | `request_invalid_inode_2_53` accepted (wire.go:318 max 2^63−1) |
| affected | `pytest -n 6` (32 files) | PASS* | 2301 passed; 3 errors fixed (PD-57, 3/3 re-run); *1 README walk red by requirement until TASK-286 |
| PD-57 | 8 files listed above | updated | old → new ids in "Earlier checks updated" |
| CHK-M12-327 | plant since 0.6.0 | red | 23 failed |
| CHK-M12-394 | plant `>` | red | 4 failed |
| CHK-M12-395 | plants uid/inode/port bounds | red | 7 / 2 / 5 failed |
| CHK-M12-396 | plant naive `started_at` | red | 4 failed |
| CHK-M12-397 | plant default `truncated` | red | 2 failed |
| CHK-M12-404..406 | extra plants (null key, cap 5,001, open item) | red | 13 / 1 / 5 failed |

## TASK-267 (Go wire types, three-state members, ServerVersion)

### Report rows (for tests/m12/report.md)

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

## TASK-268 (sock_diag codec, ordering and truncation)

### Report rows (for tests/m12/report.md)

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

## TASK-269 (process collector over fs.FS)

### Report rows (for tests/m12/report.md)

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
