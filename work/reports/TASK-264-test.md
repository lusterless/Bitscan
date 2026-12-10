# TASK-264 TEST: migration m0009 (process and socket inventory)

**Verdict: PASS** (tester, 2026-12-10). REQ-293, REQ-310 (3); TP-M12-03; checks CHK-M12-105 to -112 of `tests/m12/test-plan.md`.

## What was tested

New file `manager/tests/test_m0009_pg.py` (33 cases), written from TS §5.2 (columns, keys, checks, indexes, privileges L1202–L1208), §5.3 (retention roles, forward-only) and #156 (a). G19 is the existing `tests/test_schema_diff.py` against the current TS §5.2 block. PostgreSQL 16 through the Testcontainers harness on the session Docker daemon (29.9.3), `CI=true`, every probe a real statement as the role (`bitscan_app`, `bitscan_retention`, owner = `bitscan_migrate` + `SET ROLE bitscan_owner`), never as a superuser.

## Commands and counts (Linux, Python 3.12.3)

| Run | Result |
| --- | --- |
| G19: `pytest tests/test_schema_diff.py` | **2/2 passed** |
| `pytest tests/test_m0009_pg.py` | **33/33 passed**, 0 failed, 0 errors, 0 skipped |
| affected, `-n 4`: `test_grants, test_retention_grants_pg, test_schema_fleet, test_schema_system, test_db_migrate, test_seeds_partitions, test_security_m11, test_schema_diff, test_m0009_pg` | first run 186/196 (10 failed, see below); after the PD-57 updates and the order fix **196/196 passed**, 0 failed, 0 errors, 0 skipped |
| re-run: `pytest tests/test_grants.py tests/test_security_m11.py` | 71/71 passed |
| re-run alone on a fresh worker DB: the four formerly order-dependent `test_grants` tests | 16/16 passed |
| ruff check, ruff format, `mypy --strict --config-file manager/pyproject.toml` on the three test files | clean |

## Acceptance criteria

| Criterion | Checks | Result |
| --- | --- | --- |
| (1) G19 green incl. types, defaults, checks, ACLs | CHK-M12-105 (G19 + explicit column order after `collected_at`, keys, checks, both indexes) | PASS |
| (2) grant probes: app SELECT/INSERT/UPDATE/DELETE on both tables; app UPDATE on `inventory_snapshot` refused; retention SELECT yes, DELETE no | CHK-M12-106, -107 (plus exact ACL set) | PASS |
| (3) upgrade from `m0008` with data keeps every row; defaults null/false/`[]` | CHK-M12-108 (3 `os_info`, 6 snapshots; old-column checksums equal) | PASS |
| (4) `sctp`, port 65536, 17-char `comm` fail | CHK-M12-109 (13 refusal cases with SQLSTATE; maximal values fit; duplicate PK 23505; cascade) | PASS |
| (5) no downgrade body; runs as `bitscan_migrate` + `SET ROLE bitscan_owner` | CHK-M12-110, -111 (real `bitscan-manager db migrate`, tables owned by `bitscan_owner`, second migrate a no-op) | PASS |
| REQ-310 (3) `system_schedule` unchanged | CHK-M12-112 (rows and columns equal before/after) | PASS |

## Earlier checks updated by requirement (PD-57) and one test fix

- `test_grants.py` `APP_UPDATE`, `APP_DELETE` (M1 CHK-M1-130 to -137 matrix): `agent_process` and `agent_listen_socket` added. TS §5.2 L1202 and L1208 now list them. Red before the update: `test_app_update_matrix` and `test_app_delete_and_truncate_matrix`. Replaced by CHK-M12-106.
- `test_security_m11.py::test_no_file_was_added_to_a_frozen_folder[db/migrations/versions]` (CHK-M11-245): the folder now allows exactly m0009 (`M12_MIGRATION`), which `test_m0009_pg.py` checks in full. Every other pin is unchanged.
- Test defect fix (pre-existing, M1): four `test_grants.py` tests took `app_conn`/`retention_conn` without `migrated_db`. Under xdist they hit 42P01 when they ran first on a worker (6 + 1 of the first-run failures). Each now depends on `migrated_db`, and each passes alone on a fresh worker database. No assertion changed.

## Mutation plants (throwaway copy of `manager/` + `docs/spec/`; unmodified copy 60/60 first)

| CHK | Plant | Red |
| --- | --- | --- |
| CHK-M12-383 | `agent_listen_socket.uid INTEGER` | 3 failed: G19 `test_migrated_schema_equals_the_spec`, `test_new_tables_have_the_spec_columns[agent_listen_socket]`, `test_maximal_values_fit…` |
| CHK-M12-400 | DELETE on `agent_process` to `bitscan_retention`; UPDATE on `inventory_snapshot` to `bitscan_app` | 5 failed each (G19, ACL set, retention/app probes, static, M1 matrix) |
| CHK-M12-401 | `sockets_truncated DEFAULT true` | 3 failed (G19, column test, upgrade defaults) |
| CHK-M12-402 (extra) | `processes_truncated` before `sockets_reported_at` | 2 failed (G19, column order) |
| CHK-M12-403 (extra) | UPDATE granted on `agent_process` only | 5 failed (app probe, ACL set, static, G19, M1 matrix) |

## Notes

- The IMPL report's mypy note (8 errors) does not reproduce with `--config-file manager/pyproject.toml` (lead note, PD-16).

## Rows for `tests/m12/report.md` (lead folds in)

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
