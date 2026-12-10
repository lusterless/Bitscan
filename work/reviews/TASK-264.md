# TASK-264 REVIEW: migration m0009 (process and socket inventory)

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-293, REQ-310; TS §5.2 (L909–L912, L945–L946, L950–L975, L1202–L1208), §5.3; #156 (a); PD-53 (a), PD-57 (a). This is high risk (a migration): one approval plus the lead's second look (PD-53 (a)).

Verdict: APPROVED

## Scope reviewed

- `manager/bitscan_manager/db/migrations/versions/m0009_process_socket_inventory.py` (new; the only product file).
- Tester files:
  - `manager/tests/test_m0009_pg.py` (new, 14 tests and 33 cases).
  - `manager/tests/test_grants.py`: PD-57 matrix update and an order fix.
  - `manager/tests/test_security_m11.py`: frozen-folder allowance.

## Re-run by the reviewer (scratch venv, PostgreSQL 16 via Testcontainers on Docker 29.9.3, `CI=true`)

- `pytest -n 4` over `test_schema_diff`, `test_m0009_pg`, `test_grants`, `test_security_m11`, `test_retention_grants_pg` and `test_db_migrate`: 143 passed.
- `ruff check manager`: clean. `ruff format --check manager`: 443 formatted.

## Checks

**Spec conformance (compared line by line with TS §5.2 as it stands after #156):**
- `os_info`:
  - `processes_reported_at TIMESTAMPTZ` and `sockets_reported_at TIMESTAMPTZ`.
  - `processes_truncated` and `sockets_truncated`, both `BOOLEAN NOT NULL DEFAULT false`.
  - All four are appended after `collected_at` in spec order.
- `inventory_snapshot`: `sockets_added` and `sockets_removed`, both `JSONB NOT NULL DEFAULT '[]'`, after `collected_at`.
- `agent_listen_socket` and `agent_process` are verbatim from L950–L975. That covers types, nullability, the `protocol` and `port` CHECKs, the PKs and FK `ON DELETE CASCADE`. `ix_agent_listen_socket_port (port, protocol)` and the GIN trigram index `ix_agent_process_comm_trgm` are present.
- Grants:
  - `bitscan_app` gets UPDATE and DELETE on the two tables, matching L1202–L1204 and L1208.
  - SELECT and INSERT for the app and SELECT for retention come from the bootstrap default privileges, because the tables are created under `SET ROLE bitscan_owner`. G19 compares the ACLs.
  - There is no retention DELETE grant (TS §5.3 L1242: no retention rule for these tables).
- Nothing else changes: no other grant, index, setting or `system_schedule` change (REQ-310 (3)).
- `downgrade()` only raises, so the migration is forward-only like m0001 to m0008.
- REQ-293 (1)–(5) are each covered by CHK-M12-105 to -111. The tests include a real upgrade from an `m0008` database holding data, and the real `bitscan-manager db migrate` running as `bitscan_migrate` with `SET ROLE bitscan_owner`.

**Security invariants:**
- No string-built SQL: the statements are static literals, with no interpolation.
- No new path that disables inventory.
- The privileges are least-privilege as specified: the app cannot UPDATE `inventory_snapshot`, and retention cannot DELETE from the new tables. Both are probed.

**Scope:** one file, about 90 lines, matching the estimate. `.claude/rules/manager/database.md` is out of date, but under PD-56 (a) the user updates it, so it is correctly not touched here.

**Test edits to existing suites:**
- **`test_grants.py` `APP_UPDATE`/`APP_DELETE`:** the two tables are added. This follows from the TS §5.2 grant text (L1202 and L1208) and is the PD-57 (a) pattern. The old and new CHK ids are listed in the test report, and no other entry changed.
- **`test_security_m11.py`:** the frozen migrations folder now allows exactly `m0009` (`M12_MIGRATION`), and every other pin is unchanged. A new migration in M12 is required by REQ-293, so this is not a weakened gate, and `test_m0009_pg.py` checks the file in full.
- **The order fix:**
  - Four tests take `migrated_db` in addition to `app_conn` or `retention_conn`. The `app_conn`/`retention_conn` fixtures depend only on `pg_server` (conftest L403, L408), so without `migrated_db` a test that runs first on an xdist worker sees an unmigrated database (42P01).
  - The fix uses the same pattern the file already used (`test_v_plugin_display_name_as_app`, L334).
  - No assertion changed, so the gate is not weakened.
- **Test adequacy:**
  - Five plants are red, including G19 for a wrong type, a wrong default, wrong column order, a missing grant and an extra grant.
  - `test_migration_touches_only_the_spec_objects` pins the exact GRANT set and the target tables, using RE2.

## Findings

1. **nit:** `test_m0009_pg.py` L540–L580. The static check removes `--` comments by splitting each line on `--`. That would also cut a string literal containing `--`. None exists today, and the PG-level ACL and schema tests are the real proof. No change needed.

No blocking or should-fix findings. The lead's second look (PD-53 (a)) is still to come.
