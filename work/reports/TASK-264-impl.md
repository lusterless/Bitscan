# TASK-264, TASK-265, TASK-266 IMPL report (impl-manager)

REQ-293, REQ-294. Spec: TS §8.6 "Data key". Decision 2026-12-14 (no vault, no data migration).

## Files changed (all under manager/)
- NEW `bitscan_manager/auth/data_key.py`: `DataKeyCipher` (TotpCipher Protocol unchanged), `CipherUnavailable`, `parse_data_key`.
- `pyproject.toml` (`cryptography>=43`, PD-19 comment), `requirements.txt`, `requirements-dev.txt` (regenerated with the exact header `uv pip compile` commands, `--exclude-newer 2026-10-19T16:56:37Z` kept; the only package change is `cryptography==50.0.2` added, plus its `# via` lines).
- `config/startup.py`, `config/__init__.py`: `ServeConfig.vault_addr/totp_key_ref/vault_token` replaced by `data_key: SecretStr`; `_Loader.data_key_file`; `leftover_vault_vars()` (new export).
- `cli/serve.py`, `app.py` (503 handler `_unavailable("data key")`), `auth/totp_enrol.py` (`except CipherUnavailable`).
- DELETED `auth/vault.py` (working tree; not staged).
- TASK-266 wording only: `auth/login.py`, `api/user/kubeconfigs.py`, `services/kubeconfigs/__init__.py` (L8, L151), `api/request_log.py` (L78). `api/agent/cluster_audit.py` had no "vault" wording (it only calls `runtime.totp_cipher.decrypt`), so it is unchanged. `db/migrations/versions/m0008_cluster_audit.py` unchanged.
- After the change, `grep -ri vault manager/bitscan_manager` finds only: the `vault:v` legacy-prefix check and the OpenBao message in `data_key.py`, the `LEFTOVER_VAULT_VARS`/`leftover_vault_vars` warning code, and the unchanged migration.

## Behaviour
- Stored value: `bitscan:v1:` + base64url (padded, as `base64.urlsafe_b64encode` writes it) of nonce(12) || ciphertext || tag; AAD `bitscan-manager:v1`.
- Decrypt messages (all `CipherUnavailable`, raised outside except blocks, nothing chained, `__cause__` and `__context__` are None): prefix `vault:v` -> "stored with OpenBao before the switch; reset this user's TOTP or replace the kubeconfig"; other prefix, bad base64 (also `+` or `/`, which are not base64url), shorter than nonce+tag -> "malformed ciphertext"; InvalidTag -> "ciphertext does not match the data key". `repr` is `DataKeyCipher()`.
- `parse_data_key` uses the FIRST line of the (stripped) file (rules file says "first line"), strict `validate=True` base64, exactly 32 bytes, else `ConfigError("BITSCAN_DATA_KEY_FILE must hold a base64 32-byte key")`. An empty or unreadable file reports the loader's existing messages instead (no duplicate).
- No circular import: `data_key.py` imports `ConfigError` from `config.startup`; `startup.py` imports `parse_data_key` lazily inside `_Loader.data_key_file`.
- `serve_main` prints one stderr line before loading config when `BITSCAN_VAULT_ADDR`, `BITSCAN_TOTP_KEY_REF` or `BITSCAN_VAULT_TOKEN_FILE` is set: `serve: ignoring <names>; the vault was replaced by BITSCAN_DATA_KEY_FILE` (names only). It is printed even if start-up then fails, so an operator who forgot the new variable sees both. Values are never read.
- `ServeLifecycle` lost its `cipher` parameter (positional order is now db, shipper, flusher, tls, scheduler, catalog).

## Commands run (venv /tmp/bitscan-venv, built from hashed `requirements-dev.txt`; no manager/.venv exists in this WSL checkout)
- `ruff check manager`: clean for `manager/bitscan_manager`; 4 errors remain only in tests (import sort after removed `auth.vault`).
- `ruff format --check manager/bitscan_manager`: 204 files formatted.
- `mypy --strict bitscan_manager`: Success, no issues in 204 source files. Over `manager/` (with tests) 5 errors, all in tests below.
- Ad-hoc smoke (not a test file, nothing written to the repo): round trip, each failure message, key parse errors, and `serve_main` with a bad key file plus leftover vault vars (exit 2, one warning line, error names the variable).

## For the tester: test files that import or use removed names
`tests/fake_vault.py`, `tests/test_vault.py` (obsolete), `tests/test_config.py` (`vault_token`, `BITSCAN_VAULT_*` env fixtures), `tests/test_login_pg.py`, `tests/test_totp_enrol.py` (`VaultUnavailable`), `tests/test_catalog_service_pg.py`, `tests/test_retention_wiring.py`, `tests/test_scheduler_runner.py`, `tests/test_serve_linux.py`, `tests/test_readme_walk_linux.py`, `tests/test_readme_m5_walk_linux.py`, `tests/test_readme_m7_walk_linux.py`, `tests/test_security_m2.py`, `tests/test_security_m3.py`, `tests/test_security_m5.py` (vault env, `ServeLifecycle(` signature, or fake vault). Also `tests/certs.py` and others mention "vault" in wording only.

## Open points
- Base64url padding: written padded, accepted padded only (strict). If the spec intends unpadded, say so.
- `manager/openapi.json` not regenerated (the 503 detail text is "The data key is unavailable." instead of "The vault is unavailable."; it is a runtime message, not in the schema as far as I saw; tester to confirm via any OpenAPI contract test).

## r2 (lead ruling): log the cause of a data-key 503
- `manager/bitscan_manager/app.py` only: `_unavailable(what, *, log_cause=False)`; the CipherUnavailable registration passes `log_cause=True` and logs one WARNING `data key unavailable: <str(exc)>` through the module logger (`bitscan_manager.app`). The JSON formatter adds `request_id`, `agent_id`, `job_id` from the context vars. Only the message string is logged, never the exception object, a traceback, a value or a name; the 503 body is unchanged ("The data key is unavailable.").
- `DatabaseUnavailable` handler is unchanged (`log_cause` defaults to False, so it logs nothing new).
- Ad-hoc check (not saved): a route raising CipherUnavailable answered 503 and produced one JSON WARNING line with the request_id and the cause text.
- `ruff check manager`, `ruff format --check manager` clean; `mypy --strict manager`: no issues in 439 files (the tests now type-check too).
