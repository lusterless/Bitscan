# TASK-266 REVIEW: socket and process search query parsing and CSV (pure)

Reviewer: reviewer (M12), 2026-12-10. Round 1. REQ-306, REQ-307, REQ-308; TS §7.5, §7.1, §6.3; #160 (agreed 2026-12-10), #83 (h), #84.

Verdict: APPROVED

## Scope reviewed

- `manager/bitscan_manager/services/packages/hostdata_query.py` (new, untracked; 329 lines, 245 non-blank non-docstring lines including `__all__` and the header tables).
- `manager/tests/test_hostdata_query.py` (new, tester).
- No other file changed in `services/packages/` (`git status`, `git diff HEAD`).

## Re-run by the reviewer (scratch venv from the hashed locks)

- `CI=true python -m pytest -q tests/test_hostdata_query.py tests/test_csv_export.py tests/test_package_query.py`: 499 passed.
- `ruff check manager`: clean. `ruff format --check manager`: 442 formatted.
- `mypy --strict --config-file manager/pyproject.toml manager`: no issues in 442 files.

## Checks

**Spec conformance:**
- Socket parameters match TS §7.5 and #160:
  - `port` or `port_from`/`port_to`: inclusive, both or neither, `from ≤ to`, each 0–65,535 ((e)).
  - `protocol` is `tcp`/`udp`.
  - `address` is `any` (the default, no filter, (a)), `loopback`/`non_loopback`, or one exact IP address. `LOOPBACK_NETWORKS` equals (b).
  - `user`, the host filters and `group_by` are `port`/`host`.
- Process parameters match: `q` ≥ 3 characters or `name`, never both; `user`, `unit`, host filters; `group_by` is `name`/`host`.
- Every REQ-306 (3) and REQ-307 (3) 400 case raises `InvalidSearch`, which names parameters and never values.
- Host filters use the M5 `_os`/`_agent_id` and the M5 lengths, so parsing is the same as §7.1, as REQ-306 requires.
- The cursor scope covers the shape and every canonical filter value, and has its own `sockets:`/`processes:` prefix, so a foreign cursor gets 400 through `decode_cursor`.
- CSV:
  - Headers are the TS §7.5 row keys in order, and the group shapes are #160 (f). The file names are #160 (i).
  - `CSV_MAX_ROWS` is imported from M5 (#84). Every cell, the header included, goes through M5 `write_csv` → `escape_cell`.
  - A null is an empty cell. Other values are written as `to_jsonable_python` gives them, matching the JSON items.
- **`q`/`name` over 16 characters give 400.** TS §7.5 says the 400 rules are "the same … as §7.1", and the M5 §7.1 implementation includes the #83 (h) column-length rule. Applying it to `comm VARCHAR(16)` (TS §5.2) is consistent, and the lead has confirmed it. It is not an invented rule, but see nit 3.
- No invented fields or parameters. Port 0 is accepted, matching the DDL `CHECK (port BETWEEN 0 AND 65535)` and #160 (e).

**Security invariants:**
- No `re`: the module has no regular expressions at all, and the test file checks it statically. There is no SQL and no repository, SQLAlchemy or psycopg import.
- CSV escaping goes through the one shared `escape_cell`. Refusals carry no values, and nothing is logged.
- Nothing here touches inventory collection, tokens or agent routes.

**Scope and layering:**
- One product file, inside `services/packages/`, with imports from services only.
- The size is above the 180 estimate (nit 2).
- No unrelated edits and no dead code. `AddressMode.EXACT` is used, and `SOCKET_MAX_LEN`/`PROCESS_MAX_LEN` are exported for TASK-270's `Query(max_length=…)`.

**Tests:** 185 cases built from the spec and #160:
- 37 socket and 14 process refusals, each naming the exact parameters.
- Bounds accepted at 16, 64 and 255.
- Cursor scope: equal for the same filters, 400 for 12 other filters, 400 for a tampered cursor.
- Every trigger in every text column of both CSVs, the group rows and the header cell.
- RFC 4180 quoting and CRLF, with no BOM.

The tester's six plants all went red, so the tests can fail. 100 % line coverage of the module.

**Correctness:**
- Check order is deterministic: lengths, then enumerations, then combinations, then host filters.
- `_scope` serialises nested dataclasses, StrEnums and UUIDs (lower-case via `default=str`) the same way each time.
- Exact addresses are canonicalised through `ipaddress`, so equal INET values give one scope.
- A zone (`%`) or a CIDR is refused before PostgreSQL could raise on an INET cast.

## Cursor size with long non-ASCII hostnames (#89)

This does not belong to TASK-266. The module only produces the cursor scope, a fixed-length `kind:shape:<32 hex>`. It encodes no keys, so it adds nothing toward the 512-character cap. The keyset anchor (#160 (h): `hostname`, `comm`, `address` …) is chosen and encoded in TASK-273 (repository keyset) and TASK-278/280 (service and route). The lead's carry-over of 2026-12-10 in `work/decisions.md` already puts it there. The `test_hostdata_query.py` cases need no change.

## Findings

1. **nit:** `hostdata_query.py:23-30` imports the M5 private helpers `_os`, `_agent_id` and `_storable` across modules. Reusing them is right, because REQ-306 asks for "same parsing as §7.1". The leading underscores are now wrong, though. Fix in a later touch of `query.py`: rename them to public names (`parse_os`, `parse_agent_id`, `is_storable`) and update both callers. It does not block this task, because it would add a second file and change a frozen M5 module.
2. **nit:** the module has about 245 code lines against the ~200 guideline and the 180 estimate. About 60 of those are the `__all__` list and the CSV header and length tables, which are data, not logic. No split is needed.
3. **nit (lead):** the 400 for `q`/`name` over 16 characters (#83 (h) applied to `comm`) was confirmed by message only. To keep it traceable, add a row to `work/decisions.md`, as for the other wave-1 rulings, because TASK-270 (`max_length=16`) and the UI (REQ-312) inherit it.
4. **nit:** `str(ipaddress.ip_address(...))` prints IPv4-mapped addresses as `::ffff:7f00:1` on Python 3.12, but as `::ffff:127.0.0.1` on 3.13 and later. The INET value and the scope stay the same within one interpreter, and the tests rightly assert INET equality rather than text. No change is needed while the runtime is pinned to 3.12 (CLAUDE.md "Stack").

No blocking or should-fix findings.
