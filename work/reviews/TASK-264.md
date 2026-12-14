# Review: TASK-264, TASK-265, TASK-266 (data key replaces OpenBao; manager side)

Reviewer: reviewer-manager, 2026-12-14. REQ-293, REQ-294. Spec: TS §8.6 "Data key", §8.7, §8.1. Decisions: both 2026-12-14 rows in `work/decisions.md`.
Re-run by me: `pytest tests/test_data_key.py tests/test_config.py` 256 passed; `ruff check manager` and `ruff format --check manager` clean; `mypy --strict --config-file pyproject.toml bitscan_manager` clean; ad-hoc adversarial script against `DataKeyCipher` and `parse_data_key` (below). Imports of `config.startup`, `auth.data_key` in either order: no cycle.

## Verdicts

| Task | Verdict |
| --- | --- |
| TASK-264 `auth/data_key.py`, `cryptography`, locks | **APPROVED** |
| TASK-265 config, serve, app (incl. r2 log line), totp_enrol, vault.py deleted | **APPROVED pending TEST PASS** (finding 265-1 is a test fix, not a code fix) |
| TASK-266 vault wording | **APPROVED** |

Auth area, two approvals (TS §8.2): my approval of TASK-264 and TASK-265 is the first. **The user's second approval is still needed for both.**

## TASK-264

Crypto checked against the diff and by running it:
- AES-256-GCM through `cryptography` `AESGCM`; 96-bit nonce from `os.urandom(12)` per `encrypt` call (1,000 encryptions of one plaintext gave 1,000 distinct values); tag is the last 16 bytes of the AESGCM output and is verified by `decrypt`; AAD `bitscan-manager:v1` on both sides. Format `bitscan:v1:` + base64url(nonce || ct || tag) matches TS §8.6.
- Strict parsing: prefix, ASCII, no `+` or `/`, `validate=True`, minimum length nonce+tag. Tried: empty, `x`, bare prefix, short body, truncated, trailing garbage, `+` in body, non-ASCII, other prefix, `vault:v1:...`, another key. All raise `CipherUnavailable`; `__cause__` and `__context__` are `None`.
- `parse_data_key`: first line only, strict base64, exactly 32 bytes; empty, 31 bytes, 32 bytes plus a trailing character and a urlsafe-only alphabet key (`-`/`_`) are refused; a leading newline and extra lines are accepted (first line wins, as the spec says). Error text is the constant `BITSCAN_DATA_KEY_FILE must hold a base64 32-byte key`.
- Messages are constants naming the cause: no key, plaintext, ciphertext or name anywhere; `repr` is `DataKeyCipher()`. No oracle of concern: the only distinguishable outcomes are "malformed" and "does not match", both reach the client as the same 503 body.
- Dependency: `cryptography>=43` in `pyproject.toml` only; both lock files regenerated with the header commands; the lock diff adds `cryptography==50.0.2` with its hashes and two `# via` lines (the existing `cffi` entry gains `cryptography` as a requirer). No other package changed. `httpx` stays (HTTPS audit sink).

Findings:
1. nit, `auth/data_key.py:18`, informational: the AAD is the same constant for TOTP seeds and kubeconfigs and does not bind a row, so someone who can write the database could copy one `*_enc` value onto another row or column and it would decrypt. TS §8.6 fixes the AAD, so this is not a defect of the code, and a database writer is already inside the accepted risks (TS §8.1). No change; record it if a v2 key rotation reopens the format.

## TASK-265 (manager parts)

Checked:
- Start-up: `_Loader.data_key_file` reuses `secret_file` (missing, unreadable, empty, over 64 KiB messages unchanged), then validates through `parse_data_key`; the only text added is the constant message naming `BITSCAN_DATA_KEY_FILE`. `serve_main` returns 2. The lazy import inside `data_key_file` is correct and needed (`data_key` imports `ConfigError` from `startup`); no cycle.
- Leftover `BITSCAN_VAULT_ADDR`, `BITSCAN_TOTP_KEY_REF`, `BITSCAN_VAULT_TOKEN_FILE`: names only are printed to stderr, values are never read, and the variables are not required. `leftover_vault_vars` is the one new export.
- Fail-closed: `login.py:129` and `totp_enrol.py:115` decrypt before any state change (password already verified, so the 503 does not reveal anything to an unauthenticated caller); `kubeconfigs.py:133,162` encrypt before the transaction; `cluster_audit.py:107` decrypts after the commit, which is the ruled exception (decisions row 2 and TS §8.6: the fetch is consumed and `kubeconfig.fetch` is audit-logged; unchanged code).
- r2 log line (`app.py` `_unavailable`): `log.warning("%s unavailable: %s", what, exc)` logs the message string only, no `exc_info`, no object, no traceback; every `CipherUnavailable` message is one of three constants. The 503 body stays "The data key is unavailable." `DatabaseUnavailable` still logs nothing. Covered by `tests/test_login_pg.py:578`.
- `auth/vault.py` is deleted; `ServeLifecycle` lost the `cipher` parameter and the `close()` call (no client remains). `grep -ri 'vault\|openbao' manager/bitscan_manager` finds only: `data_key.py` (the `vault:v` prefix check and its message), `LEFTOVER_VAULT_VARS`/`leftover_vault_vars` (startup, `config/__init__`, serve), and `m0008_cluster_audit.py:48` (forward-only migration comment). `manager/openapi.json` has no vault text.
- Spec, `.claude/rules/*` and `security-invariants.md` edits match the code (variable name, `%d/data_key`, `bitscan:v1:`, exit 2, 503, fetch exception, backup advice). No "vault" remains in the TS or the rules except the deliberate "replacing the vault" sentence.
- Layering untouched; type hints complete; no new endpoint, setting or option.

Findings:
1. blocking for TEST, not for the code, `manager/tests/test_clustermax_jobs_api_pg.py:168-198`: `test_kubeconfig_stored_under_another_key_is_503_and_changes_nothing` still asserts `after == before` and `"kubeconfig.fetch" not in text`, and finishes by fetching the same job again with HTTP 200. That contradicts TS §8.6 and the lead's ruling (decisions 2026-12-14 row 2: the failed fetch uses up the job's one fetch and is audited; the scan is queued again). I ran it: it fails against the correct code. The tester must change it to assert 503, no content or `bitscan:v1` in the body, one `kubeconfig_fetch` row and one `kubeconfig.fetch` audit entry, and a retry answering 409 (not 200); then re-run that file. `test_kubeconfig_stored_before_the_switch_is_503` passes now; check it says the same about the fetch row.
2. nit, `auth/totp_enrol.py:143-146`: `DataKeyCipher.encrypt` never raises `CipherUnavailable`, so this `except` and the `pending.restore` are unreachable with the real cipher. It still honours the `TotpCipher` contract and a test double can exercise it; leave it, no change needed.
3. nit, `cli/serve.py:15-16` and `api/request_log.py:78-79`: docstring and comment lines were shortened where the wording was removed and now wrap early. Cosmetic.

No weakened assertions found in the test diff beyond the removal of the vault-specific ones (`enc:` prefix checks replaced by `bitscan:v1:`; fake vault replaced by a real `DataKeyCipher`).

## TASK-266

Docstrings and comments only: `auth/login.py`, `api/user/kubeconfigs.py`, `services/kubeconfigs/__init__.py` (L8, L151), `api/request_log.py` (L78). Accurate and no behaviour change. Remaining wording is the deliberate set listed above.

No findings.

## Open points for `main`

- None that I could not resolve from the spec and decisions. The ruling on fetch-once and the log-the-cause ruling are both implemented as recorded.
- Release step (already noted by the tester): the 0.6.0 Compatibility sentence in `manager-operations.md` and its `check_no_openbao.py` allow-list entry.
