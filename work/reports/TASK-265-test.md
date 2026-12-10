# TASK-265 TEST: agent-route contract (manager) and heartbeat `server_version`

**Verdict: PASS** (tester, 2026-12-10), against IMPL revision 1 (inode bound 2^53−1, lead decision). REQ-294, REQ-295, REQ-296 (field bounds at model level), REQ-309; TP-M12-01, TP-M12-04; checks CHK-M12-050 to -054, -056, -060 to -062, -120 to -122 of `tests/m12/test-plan.md`.

Known red by requirement, not a TASK-265 defect: `test_readme_walk_linux.py::test_every_documented_request_behaves_as_the_readme_says`. README L630 still documents the 0.6.0 heartbeat answer; that README fact belongs to TASK-286 (W5). Lead decision (a), 2026-12-10: it stays red by requirement until TASK-286 updates README L630 (owner TASK-286), then the walk row is rewritten (CHK-M12-307). This is carried the same way as G16 until TASK-279.

Cross-task finding, sent to impl-agent-267: the Go wire type bounds the inode at 2^63−1 (`agent/internal/agent/wire/wire.go:318`), so the shared fixture `inventory/request_invalid_inode_2_53` is accepted on the Go side. That leaves the G30 Go half red until TASK-267 is fixed. The manager half is green.

## What was tested

- **Shared contract fixtures (TP-M12-01):** 60 new files under `manager/tests/contract/fixtures/` (manifest 286 → 346, insertions only), built by a scratch generator from TS §6.5 L1415–L1416, #162, #165 and the 2^53−1 decision.
  - 5 valid inventory bodies: both present with every bound, both null, present + null, one missing, empty items.
  - 46 invalid inventory bodies covering extra_key (incl. a socket `pid` and process `cmdline`/`environ`), missing_key, wrong_type, range, format, enum, over/under_length and unstorable. The lone-surrogate case is a `schema_gap`.
  - 2 valid and 7 invalid heartbeat responses (`server_version` pattern, 32/33 chars, type, extra key).
  - Two duplicate-key fixtures (#162 (f)) are held back for TASK-271 TEST (CHK-M12-055): IMPL scope puts that check in the decoder.
- **New test files:**
  - `test_versions_server_version.py` (61): the gate, with dpkg as oracle; the 0.5.0 gate unchanged; `__version__` pattern; service answer.
  - `test_heartbeat_server_version_pg.py` (10): the real route on PostgreSQL; key absent (never null) below 0.7.0; equal to `__version__` from 0.7.0; per-beat gate; no job or command key.
  - `test_m12_contract.py` (14): missing / null / present kept apart for all 9 combinations; the N−1 body's field set; model caps 5,000 / 2,000 with either `truncated`; exported member and item schemas, incl. inode max 2^53−1.

## Commands and counts (Linux, Python 3.12.3, `CI=true`, PostgreSQL 16 in Docker)

| Run | Result |
| --- | --- |
| new files (85 cases) | **85/85 passed** |
| `pytest tests/test_contract_agent.py` (incl. 136 new fixture cases) | 713/713 passed (after the PD-57 update) |
| affected, `-n 6`: 32 files (heartbeat, contract, inventory decode/route/fuzz, security M2/M3/M11, invariants M3, M11 contract, auth, settings, enrolment, metrics, sweep, jobs, rotation, README walk and the new files) | **2301 passed, 1 failed (README walk, by requirement), 3 errors** (M3 security fixture setup, PD-57) |
| re-run of the 3 errors after the PD-57 update | **3/3 passed** |
| G6: export twice with Python 3.12, `cmp` against `manager/openapi.json` | byte-identical; diff vs HEAD 212 insertions, 0 deletions |
| ruff check, ruff format, `mypy --strict --config-file manager/pyproject.toml manager` | clean (446 files) |
| G30 Go half: `go test -count=1 ./internal/agent/wire/` (manifest count updated to 346) | 1 failure, `request_invalid_inode_2_53` (TASK-267 defect, above); every other M12 fixture passes |

## Acceptance criteria

| Criterion | Checks | Result |
| --- | --- | --- |
| REQ-294 (1) versions without / with `server_version`; `max_parallel_jobs` unchanged | CHK-M12-060, -061, -120 | PASS |
| REQ-294 (2) response with `server_version` validates in Python (Go 0.7.0: TASK-267) | CHK-M12-053 | PASS (manager side) |
| REQ-294 (3) no key beyond the five | CHK-M12-121, -122 | PASS |
| REQ-295 (1) shared fixtures, Python side | CHK-M12-050, -051, -054 | PASS |
| REQ-296 (2) each field case refused by the model | CHK-M12-051, -056 | PASS |
| G6 green | CHK-M12-122 / -312 | PASS |

## Earlier checks updated by requirement (PD-57)

Old → new; every other assertion kept:
- `test_contract_agent.py::test_heartbeat_response_exact` (CHK-M3-014) → five properties with the `server_version` pattern and max 32 (CHK-M12-122).
- `test_heartbeat_api_pg.py`: `ok()` and the OpenAPI row (CHK-M3-235 ff.). The test agents report 1.0.0 and so get `NEW_KEYS` with `server_version == __version__`; the 0.5.0 matrix asserts the new key only for ≥ 0.7.0 (→ CHK-M12-120).
- `test_fleet_services_unit.py::test_heartbeat_answers_only_the_current_configuration` → the answer carries `__version__` for 1.2.0.
- `test_inventory_api_pg.py::test_openapi_documents_the_inventory_operation` → five properties, three required (→ CHK-M12-122).
- `test_invariants_m3.py` `HEARTBEAT_OPTIONAL` gains `server_version`.
- `test_security_m3.py` agent chain (3 tests) → sorted keys include `server_version`.
- `test_m11_contract.py::test_earlier_components_are_byte_identical` (CHK-M11-2xx) → the digest helper also strips the M12 additions (4 new schemas, two members, `server_version`, the new `InventoryBody` description).
- `agent/internal/agent/wire/contract_test.go` `manifestEntries` 286 → 346.

## Mutation plants (throwaway copy; unmodified copy 933/933 first)

| CHK | Plant | Red |
| --- | --- | --- |
| CHK-M12-327 | `SERVER_VERSION_SINCE = "0.6.0"` | 23 failed (service and route rows for 0.6.x) |
| CHK-M12-394 | gate `>` instead of `>=` | 4 failed (0.7.0 rows incl. the dpkg oracle and the route) |
| CHK-M12-404 (extra) | route copies `server_version` unconditionally (null to old agents) | 13 failed |
| CHK-M12-395 | uid max 2^31−1; inode max 2^63−1; port min 1 | 7, 2, 5 failed |
| CHK-M12-396 | naive `started_at` accepted | 4 failed |
| CHK-M12-397 | member `truncated` defaults to false | 2 failed |
| CHK-M12-405 (extra) | processes cap 5,001 | 1 failed |
| CHK-M12-406 (extra) | `ProcessItem` open to extra keys | 5 failed (`cmdline`, `environ` fixtures) |

## Notes for the reviewer

- `InventoryBody` now carries a description, "…by `"listen_sockets" in body.model_fields_set`…". That puts a Python implementation detail into the public OpenAPI document. Nit; not asserted.
- The Python `HeartbeatResponse` model accepts `server_version: null`, while the exported schema does not. This is the same as `max_parallel_jobs`, so it is recorded, not asserted. The route never emits null (plant CHK-M12-404 is red).

## Rows for `tests/m12/report.md` (lead folds in)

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
| G30 (Go half) | `go test -count=1 ./internal/agent/wire/` | FAIL then PASS | first run: `request_invalid_inode_2_53` accepted (wire.go:318 max 2^63−1, TASK-267); after the TASK-267 fix the single test re-run passes (see TASK-267 report) |
| affected | `pytest -n 6` (32 files) | PASS* | 2301 passed; 3 errors fixed (PD-57, 3/3 re-run); *1 README walk known-red-by-requirement (owner TASK-286, lead decision (a)) |
| PD-57 | 8 files listed above | updated | old → new ids in "Earlier checks updated" |
| CHK-M12-327 | plant since 0.6.0 | red | 23 failed |
| CHK-M12-394 | plant `>` | red | 4 failed |
| CHK-M12-395 | plants uid/inode/port bounds | red | 7 / 2 / 5 failed |
| CHK-M12-396 | plant naive `started_at` | red | 4 failed |
| CHK-M12-397 | plant default `truncated` | red | 2 failed |
| CHK-M12-404..406 | extra plants (null key, cap 5,001, open item) | red | 13 / 1 / 5 failed |
