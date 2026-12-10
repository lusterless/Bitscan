# TASK-266 TEST: socket and process search parsing and CSV (pure)

**Verdict: PASS** (tester, 2026-12-10). REQ-306, REQ-307, REQ-308; TP-M12-06; checks CHK-M12-001 to -009 of `tests/m12/test-plan.md`, rows in `tests/m12/report.md` "TASK-266".

## What was tested

New file `manager/tests/test_hostdata_query.py` (185 cases), written from TS §7.5, §6.3, #160 and #84 before reading the module, then extended for the module's branches. Bound to the IMPL names `parse_socket_search`, `parse_process_search`, `SocketQuery`/`ProcessQuery.cursor_scope()`, `LOOPBACK_NETWORKS`, `SOCKET_CSV_HEADERS`, `PROCESS_CSV_HEADERS`, `CSV_FILE_NAMES`, `CSV_MAX_ROWS`, `csv_document`.

## Commands and counts (Linux, Python 3.12.3, `CI=true`)

| Run | Result |
| --- | --- |
| `python -m pytest -q tests/test_hostdata_query.py` | **185/185 passed**, 0 failed, 0 errors, 0 skipped |
| affected: `tests/test_csv_export.py tests/test_package_query.py tests/test_hostdata_query.py` | **499/499 passed**, 0 failed, 0 errors, 0 skipped |
| line coverage of `services/packages/hostdata_query.py` from this file | 100.00 % (150/150) |
| `ruff check manager`; `ruff format --check manager`; `mypy --strict --config-file manager/pyproject.toml manager` | clean; 442 formatted; no issues |

## Acceptance criteria

| Criterion | Checks | Result |
| --- | --- | --- |
| REQ-306 (3) every socket 400 case | CHK-M12-002, -005 | PASS |
| REQ-307 (3) every process 400 case | CHK-M12-004, -005 | PASS |
| valid combinations parse to the expected filter values | CHK-M12-001, -003, -006 | PASS |
| REQ-308 (1) formula escaping in every column of both CSVs | CHK-M12-007, -008 | PASS |

## Mutation plants (throwaway copy, unmodified copy 185/185 first)

CHK-M12-338 (no `escape_cell`) 76 red; CHK-M12-339 (`q` of 2 accepted) 1 red; CHK-M12-398 (reversed range, one-sided range) 1 and 2 red; CHK-M12-399 (mapped loopback missing) 10 red; CHK-M12-380 (`import re`) ruff TID251. All 6 red.

## Notes

- `q` or `name` longer than 16 characters gives 400. TS §7.5 and #160 do not say this; it is the M5 #83 (h) column-length rule applied to `comm` VARCHAR(16). It is asserted as such, and `main` has been told.
- An exact address is normalised (`::ffff:127.0.0.1` → `::ffff:7f00:1`). The test asserts the same INET value, not the text.
- Things left for later tasks: the `limit` bounds (route, CHK-M12-182), the 100,001-row refusal (service, CHK-M12-174), and cursor key size with long non-ASCII hostnames (the IMPL heads-up; TASK-273/280).

## Rows for `tests/m12/report.md` (the harness refuses that write from a tester sub-agent; lead folds in)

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
