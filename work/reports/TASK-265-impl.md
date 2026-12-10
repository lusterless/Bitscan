# TASK-265 IMPL: agent-route contract (manager)

REQ-294, REQ-295, REQ-296 (field bounds only), REQ-309. TS §3.3, §3.4, §6.5; #162, #165, PD-55.

## Files

| File | Change |
| --- | --- |
| `manager/bitscan_manager/api/agent/schemas.py` | `ListenSocketItem`, `ProcessItem`, `ListenSockets`, `Processes`; `InventoryBody.listen_sockets` / `processes` (optional, default `None`); `HeartbeatResponse.server_version` (optional, never null in the schema, as `max_parallel_jobs`); new constants `U32`, `IP_ADDRESS_PATTERN`, `SERVER_VERSION_PATTERN`; types `IpAddressText`, `ServerVersion`, `UserName`, `Uid` |
| `manager/bitscan_manager/services/agents/versions.py` | `SERVER_VERSION_SINCE = "0.7.0"`, `sends_server_version()`; the shared rule moved to `_at_least()` (`sends_parallel_jobs` behaviour unchanged) |
| `manager/bitscan_manager/services/agents/heartbeat.py` | `HeartbeatAnswer.server_version: str | None = None` (last field, default keeps existing 4-argument constructions equal); filled with `bitscan_manager.__version__` when `sends_server_version(agent_version)` |
| `manager/bitscan_manager/api/agent/heartbeat.py` | **Added to the task with main's approval (2026-12-10).** The route builds `HeartbeatResponse` field by field with `response_model_exclude_unset=True`, so without it the service value never reached the wire. Change: copy `answer.server_version` when not `None` (absent, never null), plus the docstring line. Nothing else. |
| `manager/openapi.json` | Re-exported, 212 insertions, 0 deletions |

## Contract details

- Socket item: `protocol` `tcp`/`udp`; `address` IPv4 or IPv6 with no prefix and no zone (RE2 pattern, then `ipaddress.ip_address`; `fe80::1%eth0` and `10.0.0.0/8` refused, #162 (d)); `port` 0–65,535 (0 accepted, #162 (g)); `uid` 0–4,294,967,295; `user_name` null or 1–64 chars, no NUL; `inode` 0–2^53−1 (`JSON_SAFE_MAX`; see below).
- Process item: `pid`, `ppid` 0–2^31−1; `uid`; `user_name`; `comm` 1–16 chars, no NUL; `started_at` RFC 3339 with offset (existing `Timestamp`, normalised to UTC); `systemd_unit` null or 1–255 chars, no NUL.
- Nullable item fields are required (present, may be null), as every nullable field in the agent contract. Unknown keys refused (`_Closed`).
- Members: `{truncated: bool, items: [...]}` closed; `items` max 2,000 sockets / 5,000 processes (model level, as `packages` max 50,000). The decoder's early count check with audit, the three-state enum in `DecodedInventory` and duplicate-key checks (#162 (f)) are TASK-271, not here.
- Tri-state: missing vs null is `"listen_sockets" in body.model_fields_set` (checked: `{}` gives empty set, `null` gives the name with value `None`).
- `server_version`: pattern `^[0-9]+\.[0-9]+\.[0-9]+([.+~-][0-9A-Za-z.+~-]*)?$`, max 32 (#165 (a)), RE2 at validation and in the schema. Sent value is `bitscan_manager.__version__` unchanged (currently `0.6.0`).
- Gate (checked by hand): `0.6.0-1`, `0.6.9`, `0.7.0~pre1-1`, `dev` → no key; `0.7.0`, `0.7.0-1`, `0.8.0-1` → key.

## Gates (Linux, Python 3.12 venv in the scratchpad built from `requirements.txt` with `--require-hashes` + `requirements-dev.txt`; no `manager/.venv` here)

- `ruff check manager`: pass. `ruff format --check manager`: pass.
- `mypy --strict --config-file manager/pyproject.toml manager`: no issues in 441 source files. (A first run without `--config-file` showed 8 errors in untouched `api/user/*` files; they came from missing the project config, not from code. Main confirmed the same result on HEAD.)
- OpenAPI: `python -m bitscan_manager.app <file>` twice, byte-identical; diff against the committed file is insertions only. Note: exporting with Python 3.13 also rewrites 11 status descriptions ("Content Too Large", "Unprocessable Content"); the committed export was made with 3.12, as `pyproject.toml` requires.

## For the tester and reviewer

- **Revision 1 (main's decision, 2026-12-10):** `inode` max is `JSON_SAFE_MAX` (2^53−1), not #162 (b)'s 2^63−1, per builder-checklist item 3 (TASK-048 r2: exported bounds must be exact). The kernel's sock_diag `idiag_inode` is a `__u32`, so no real value is lost; only the exported and validated bound narrows. `openapi.json` re-exported on Python 3.12 (`"maximum": 9007199254740991`), still 212 insertions and 0 deletions against HEAD, two exports byte-identical. A 2^53 inode is now refused (422 once TASK-271 decodes).
- The Python `HeartbeatResponse` model accepts `server_version: null` on validation (same as the existing `max_parallel_jobs`); the exported schema does not allow null, and the route never sets it to null.
- Re-run: heartbeat suites (route + `test_fleet_services_unit.py`), agent contract suite (`test_contract_agent.py`, fixtures TP-M12-01), inventory decode suite (model change), G6 (openapi), G34 route walk. G16 is expected red until TASK-279.
