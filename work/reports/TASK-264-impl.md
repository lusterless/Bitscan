# TASK-264 IMPL: migration m0009 (process and socket inventory)

REQ-293, REQ-310. TS §5.2 (os_info, inventory_snapshot, agent_listen_socket, agent_process, privileges), §5.3; #156 (a), decisions 2026-12-10.

## What changed

One new file: `manager/bitscan_manager/db/migrations/versions/m0009_process_socket_inventory.py` (revision `m0009`, down_revision `m0008`). No other file touched.

Statements, in order:
1. `ALTER TABLE os_info ADD COLUMN processes_reported_at TIMESTAMPTZ, sockets_reported_at TIMESTAMPTZ, processes_truncated BOOLEAN NOT NULL DEFAULT false, sockets_truncated BOOLEAN NOT NULL DEFAULT false` (appended after `collected_at`, spec order, per #156 (a)).
2. `ALTER TABLE inventory_snapshot ADD COLUMN sockets_added JSONB NOT NULL DEFAULT '[]', sockets_removed JSONB NOT NULL DEFAULT '[]'` (appended after `collected_at`).
3. `CREATE TABLE agent_listen_socket` verbatim from TS §5.2 (protocol CHECK tcp/udp, port CHECK 0–65535, PK `(agent_id, protocol, address, port, inode)`, FK to agent ON DELETE CASCADE).
4. `CREATE INDEX ix_agent_listen_socket_port ON agent_listen_socket (port, protocol)`.
5. `CREATE TABLE agent_process` verbatim (comm VARCHAR(16), PK `(agent_id, pid)`).
6. `CREATE INDEX ix_agent_process_comm_trgm ON agent_process USING gin (comm gin_trgm_ops)` (pg_trgm already created by bootstrap).
7. `GRANT UPDATE ON agent_process, agent_listen_socket TO bitscan_app`.
8. `GRANT DELETE ON agent_process, agent_listen_socket TO bitscan_app`.

SELECT/INSERT for `bitscan_app` and SELECT for `bitscan_retention` come from the existing default privileges (tables created under `SET ROLE bitscan_owner`). No retention DELETE grant (TS §5.3: no retention rule for these tables). No other grant, index, setting or `system_schedule` change (REQ-310). `downgrade()` raises `NotImplementedError` (forward-only), as in m0001–m0008.

## Gates (run on Linux in this session)

- `ruff check manager && ruff format --check manager`: PASS.
- `mypy --strict manager` (scratch venv with `requirements.txt` + `requirements-dev.txt`): no error in m0009. 8 errors remain in `api/user/packages.py`, `api/user/agents.py`, `api/user/enrolment.py` (Literal arg-type), not touched by this task; an earlier run also showed `api/agent/heartbeat.py:79` (`server_version`), from another task's in-progress edits in the working tree. The package could not be installed editable offline (build-deps download), so mypy ran against the source tree.
- Not run: tests (tester's job).

## For the tester

- Run TP-M12-03 (`manager/tests/test_m0009_pg.py`): G19 against the current TS §5.2 block, REQ-293 (2) grant probes, upgrade from m0008 with data, REQ-293 (4) CHECK/type rejections.
- `manager/tests/test_security_m11.py:296` maps per-migration files; it may need an m0009 entry if that list must be exhaustive.
- `.claude/rules/manager/database.md` still lists the old app UPDATE/DELETE tables; per PD-56 the user updates it. The migration follows the spec (TS §5.2 L1202–L1208).
- `deploy/runbooks/manager-operations.md` mentions m0008 as the latest migration; that is release-task scope (W5), not changed here.
