# TASK-266 IMPL: socket and process search query parsing and CSV (pure)

REQ-306, REQ-307, REQ-308; TS §7.5, §7.1, §6.3; #160 (agreed 2026-12-10), #84, #83 (h).

## Files

- New: `manager/bitscan_manager/services/packages/hostdata_query.py` (about 330 lines with docstrings and the header/constant tables; about 190 of logic).
- No other file changed. `services/packages/__init__.py` does not re-export the new names; import from `bitscan_manager.services.packages.hostdata_query`.

## What it provides

- `parse_socket_search(params) -> SocketQuery`, `parse_process_search(params) -> ProcessQuery`. `params` is `Mapping[str, str | None]` of raw query text (None = absent), as M5 `parse_search`. Failures raise M5's `InvalidSearch(params)` (re-exported), naming parameters only, never values.
- `SocketFilter(port_from, port_to, protocol, address_mode, address, user, hosts)`, `ProcessFilter(q, name, user, unit, hosts)`, `HostFilter(os_id, os_version_id, tag, host, agent_id)`; enums `Protocol`, `AddressMode` (`any`, `loopback`, `non_loopback`, `exact`), `SocketGroupBy` (`port`, `host`), `ProcessGroupBy` (`name`, `host`).
- `SocketQuery` / `ProcessQuery` with `shape()` (`rows` or the group_by value) and `cursor_scope()` = `sockets:<shape>:<digest>` / `processes:<shape>:<digest>`, a SHA-256 over the canonical filter (lower-case UUID, enum values, ints). The route passes it to `decode_cursor`, so a cursor from other filters or another group_by is a 400.
- `LOOPBACK_NETWORKS = ("127.0.0.0/8", "::1/128", "::ffff:127.0.0.0/104")` for TASK-273 (#160 (b)).
- `SOCKET_MAX_LEN`, `PROCESS_MAX_LEN` (for TASK-270's `Query(max_length=…)`).
- CSV: `SOCKET_CSV_HEADERS`, `PROCESS_CSV_HEADERS` (keyed by shape), `CSV_FILE_NAMES` (`sockets.csv`, `processes.csv`), `CSV_MAX_ROWS` (the M5 100,000 constant, imported from `search.py`), and `csv_document(header, items)`, which reads the attribute named by each header key from each item and writes through M5 `write_csv` (so every cell, header included, goes through `escape_cell`, RFC 4180 quoting, CRLF).

## Rules implemented (check order: lengths, enumerations, combinations, host filters)

Sockets:
- `user` (≤ 64), `address` (≤ 45), `os`, `tag`, `host` (M5 lengths): empty, over length, U+0000 or a lone surrogate → 400 on that name.
- `protocol` not `tcp`/`udp` (case-sensitive) → `protocol`. `group_by` not `port`/`host` → `group_by`.
- `address`: `any` (default, no filter), `loopback`, `non_loopback`, or one IP address; a `%` (zone) or unparseable text → `address`. An exact address is stored in Python's canonical text form (`::FFFF:127.0.0.1` → `::ffff:7f00:1`; same INET value).
- `port` with `port_from` and/or `port_to` → names the ones given. Only one of `port_from`/`port_to` → both names. A port that is not 1–5 ASCII digits or is over 65,535 → that name. `port_from > port_to` → both names. `port=N` parses to `port_from = port_to = N` (inclusive, #160 (e)).
- Host filters: `os`, `agent_id` exactly as package search (M5 `_os`, `_agent_id`, hyphenated UUID only).

Processes:
- `q`, `name` (≤ 16, the `comm` column), `user` (≤ 64), `unit` (≤ 255), host filters: as above.
- `group_by` not `name`/`host` → `group_by`; `q` shorter than 3 → `q`; `q` with `name` → `name, q`.

CSV: a null value is an empty cell; UUIDs, instants and addresses are written as the JSON response writes them (`pydantic_core.to_jsonable_python`, e.g. `2026-12-10T00:00:00Z`), so CSV rows equal JSON items (REQ-308 (2)).

## Decisions the tester and later tasks should know

- Over-length values give 400, following the M5 #83 (h) rule (column lengths). So `q` or `name` longer than 16 characters is a 400, not an empty result.
- `port=80` and `port_from=80&port_to=80` give the same filter and therefore the same cursor scope (identical result sets).
- Cursor key encoding/decoding (anchors) is not in this task; it belongs to the route/service (TASK-270/273/278/280). Heads-up for those: #160 (h) puts the last row's text keys (`hostname`, `comm`, `address`) in the cursor, and the M2 cursor cap is 512 characters with `ensure_ascii` JSON (#89). A 255-character non-ASCII hostname at a page boundary would exceed it; worth a test in TASK-273/280.
- Imports M5 private helpers `_os`, `_agent_id`, `_storable` from `query.py` so the host-filter parsing stays identical.

## Gates (Linux, scratch venv with `pip install --require-hashes -r manager/requirements.txt -r manager/requirements-dev.txt`)

- `ruff check manager`: All checks passed.
- `ruff format --check manager`: 441 files already formatted.
- `mypy --strict manager`: 8 errors in 3 files, none in this file: `api/user/packages.py` (3), `api/user/agents.py`, `api/user/enrolment.py` (pydantic Literal/Page arg-type). These files are untouched by this task; they look pre-existing with the pinned mypy 2.4.0 in this environment. `hostdata_query.py` has 0 errors.
- Smoke check (not a test): every 400 case above raised with the expected names; a cursor scope from an upper-case `agent_id` equals the lower-case one; a CSV row with `=h,x` hostname came out as `"'=h,x"`.
