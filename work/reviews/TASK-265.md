# TASK-265 REVIEW: agent-route contract (manager), heartbeat `server_version`, OpenAPI export

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-294, REQ-295, REQ-296 (field bounds), REQ-309; TS §3.3 L207, §6.5 L1377, L1415–L1416; #162, #165; PD-53 (two approvals: this is the first, the lead reads second), PD-55, PD-57.

Verdict: APPROVED

## Scope reviewed

Product files (`git diff HEAD`):
- `manager/bitscan_manager/api/agent/schemas.py`.
- `manager/bitscan_manager/api/agent/heartbeat.py` (+3 lines; added to the task by the lead, decisions 2026-12-10).
- `manager/bitscan_manager/services/agents/versions.py`.
- `manager/bitscan_manager/services/agents/heartbeat.py`.
- `manager/openapi.json` (generated, 212 insertions, 0 deletions).

About 120 hand-written lines across 4 files plus the generated document, within the limits.

Tester files:
- New: `test_versions_server_version.py`, `test_heartbeat_server_version_pg.py`, `test_m12_contract.py`, and 60 shared fixtures (manifest 286 → 346).
- PD-57 edits:
  - `test_contract_agent.py`, `test_heartbeat_api_pg.py`, `test_fleet_services_unit.py`, `test_inventory_api_pg.py`.
  - `test_invariants_m3.py`, `test_security_m3.py`, `test_m11_contract.py`.
  - `agent/internal/agent/wire/contract_test.go` (manifest count).

## Re-run by the reviewer (scratch venv; PostgreSQL 16 in Docker; `CI=true`)

- `pytest -n 6` over the 3 new files and the 7 updated Python suites: **1200 passed**.
- `ruff check manager`: clean. `ruff format --check manager`: 446 formatted.
- `mypy --strict --config-file manager/pyproject.toml manager`: no issues in 446 files.
- G6:
  - I re-exported the document with `python -m bitscan_manager.app` and compared it byte for byte (`cmp`) with `manager/openapi.json`: identical.
  - Against HEAD: 212 insertions and 0 deletions.

Known carries, not defects of this task:
- The README walk is red until TASK-286.
- G16 is red until TASK-279.
- The G30 Go half is red until TASK-267 bounds the inode at 2^53−1 (`wire.go:318`).

## Checks

**TS §3.3 / §6.5 heartbeat:**
- `server_version` is filled with `bitscan_manager.__version__` unchanged (#165 (a)), and only when `sends_server_version(agent_version)`.
- The gate is `versions.compare(...) >= "0.7.0"` through the shared `_at_least`. A version that does not start with a digit is treated as older, and `0.7.0~pre1-1` sorts before `0.7.0` (#165 (d)).
- `sends_parallel_jobs` behaviour is unchanged, because the same body was moved into `_at_least`.
- The route copies the value only when it is not `None`. With `response_model_exclude_unset`, the key is therefore absent for older agents, never null. The tester's plant CHK-M12-404 (unconditional copy) goes red.
- The exported `server_version` is string-only, with the #165 pattern and max 32. It is not in `required`, and the `required` list is unchanged.
- The answer has at most the five REQ-294 (3) keys, and still carries no job or command.
- The pattern is checked with RE2 (`_matching` compiles with `re2`).

**TS §6.5 inventory members, missing vs null:**
- `listen_sockets` and `processes` are `Model | None = None` and not in `required`. The exported schema is `anyOf [$ref, null]`, which matches L1415's `{…} | null`.
- Missing and null stay distinguishable through `model_fields_set`. All 9 combinations are proven in `test_m12_contract.py`. Turning that into the decoded three-state is TASK-271's job.
- Member objects are closed `{truncated, items}`: `truncated` is required (plant CHK-M12-397 is red), and the model caps `items` at 2,000 sockets and 5,000 processes.
- **No unknown keys:** every new model is `_Closed` (`additionalProperties: false`), and an item with a socket `pid` or a process `cmdline` or `environ` is refused. Plant CHK-M12-406 (open `ProcessItem`) is red.

**Field bounds (REQ-296, #162):**
- `protocol` is `tcp` or `udp`.
- `address` is IPv4 or IPv6 with no prefix and no zone: an RE2 pattern followed by `ipaddress.ip_address`, so `%` is refused (#162 (d)).
- `port` is 0–65,535, and port 0 is accepted (#162 (g)).
- `uid` is 0–2^32−1.
- `user_name` is null or 1–64 characters, with no NUL.
- `pid` and `ppid` are 0–2^31−1.
- `comm` is 1–16 characters, with no NUL.
- `started_at` uses the existing offset-required `Timestamp`.
- `systemd_unit` is null or 1–255 characters.
- `inode` is 0–2^53−1, against #162 (b)'s 2^63−1. The lead's decision of 2026-12-10 in `work/decisions.md` (builder-checklist item 3: exported bounds must be exact) authorises this, so it is not a spec deviation. The DDL column stays `BIGINT`, and the kernel value is 32-bit.
- Nullable item fields are required-but-nullable, as everywhere else in the agent contract.

**Security invariants:**
- No signing, push or command path. The heartbeat is still configuration only.
- RE2 is used for both new patterns, and `re` is not imported.
- Nothing logs a body or a token.
- `ProcessItem` cannot carry a command line or an environment (TS §3.4, §8.1 row "Process and socket inventory").

**Layering:** the version gate lives in `services/agents/versions.py`, and the service fills the answer. The route only copies fields, as it already did for `max_parallel_jobs`.

**PD-57 test edits:**
- Each one adds `server_version` or the two members where the spec now requires them:
  - the heartbeat key sets in M3 security and invariants;
  - the unit answer for 1.2.0;
  - the heartbeat and inventory OpenAPI rows.
- `test_m11_contract.py` keeps its byte-identity check on the earlier components. The digest helper removes exactly the M12 additions (`HeartbeatResponse.server_version`, the two `InventoryBody` members, the new `InventoryBody.description`), and the four new schemas join the "added" set. No earlier assertion was loosened. The base schema count and digest are unchanged.
- The tests can fail: the tester planted 8 defects and every one went red, including the gate boundary (`>` versus `>=`), the gate at 0.6.0, the uid, inode and port bounds, and a naive `started_at`.

## Findings

1. **nit:** `api/agent/schemas.py`, the `InventoryBody` docstring, which pydantic exports as the OpenAPI `description`. It names a Python implementation detail (`` `"listen_sockets" in body.model_fields_set` ``) in the public contract that the Go agent and the generated web client read. Fix when the file is next touched (for example in TASK-271): end the docstring at the user-level meaning: "missing (an agent older than 0.7.0) differs from null (the source failed); both keep the previous rows". Then re-export, and update the `test_m11_contract.py` strip if the text changes.
2. **nit:** `api/agent/schemas.py`, `HeartbeatResponse.server_version`. The Python model accepts `null` on validation while the exported schema does not. This matches the existing `max_parallel_jobs` pattern, and the route never emits null (plant CHK-M12-404). No change.
3. **nit (planner):** REQ-296 in `work/requirements.md` and #162 (b) still say `inode` 0–2^63−1. Annotate REQ-296 with the 2026-12-10 decision (2^53−1), so that the TASK-271 decoder tests and the TASK-267 Go fix use the same bound.

No blocking or should-fix findings. The second approval (lead, PD-53) is still to come.
