# M12 test plan (data key replaces OpenBao)

Owner: tester. Scope: TASK-264 to TASK-269 (REQ-293 DataKeyCipher, REQ-294 start-up config and removal of the vault code, REQ-295 deploy, runbooks and README). Spec: TS §8.6 "Data key" (owner decision 2026-12-14), §8.7 manager unit, §5.2 comments. Plans: `work/plans/data-key.md`, `/root/.claude/plans/leave-out-2-plan-happy-gizmo.md` (Phase 3 and Verification). The plan was drafted from the spec paragraph, the plan files and the two IMPL reports before the tests were written; the implementation was read afterwards for branches (padding, first line, error text).

`bm/` = `manager/bitscan_manager/`, `mt/` = `manager/tests/`.

## Conventions

- Type: **CODE** = unit, static or text check on the tree (no database, no running service). **APP** = the real code against PostgreSQL 16 (Testcontainers), a real `serve` process, or a systemd container.
- Python tests run on Linux in WSL2 with Docker, `CI=true`, `pytest -n 4` (one PostgreSQL container per worker); Windows has no pytest run. Venv `/tmp/bitscan-venv` built from the hashed `requirements-dev.txt`.
- Results are totals (`passed/total`) with failed, errors and skipped. A failing test is re-run alone by node id as its own row.
- Expected values come from TS §8.6 and the plan, with `cryptography`'s `AESGCM` called directly as the independent oracle. Where the spec is silent the behaviour is recorded, not asserted (padding of the base64url body, extra `=` after a valid body).
- Parametrize ids must not hold random values (pytest-xdist collects the same ids in every worker): a rule found and applied in `mt/test_data_key.py`.
- Mutation plants (full rigor: auth): a copy of `bm/` in a scratch folder with one change, the test file run against it with `--import-mode=importlib` and `PYTHONPATH` set; red = the file fails.
- The web UI build (`web/` -> `bm/webui`) needs Node; this WSL has none. Tests that start `serve` with the UI folder are NOT RUN here and are listed by file.

## Expected values (TS §8.6 Data key, plan)

| Item | Expected |
| --- | --- |
| Stored value | `bitscan:v1:` + base64url (padded) of nonce (12 random bytes) + ciphertext + tag (16); AES-256-GCM; AAD `bitscan-manager:v1` |
| Key file | `BITSCAN_DATA_KEY_FILE`: 32 random bytes, base64, **first line**; missing or not exactly 32 bytes: exit 2, message names the variable, never the key |
| Undecryptable value (wrong key, damaged, pre-switch) | `CipherUnavailable` -> HTTP 503, changes nothing; message names the cause only: `vault:v` -> "stored with OpenBao before the switch; reset this user's TOTP or replace the kubeconfig"; bad prefix, bad base64, shorter than nonce+tag -> "malformed ciphertext"; wrong key, tampering, wrong AAD -> "ciphertext does not match the data key" |
| Leaks | no key, plaintext or ciphertext in `repr`, `str`, `__cause__`, `__context__`, logs, audit, responses |
| Leftover variables | `BITSCAN_VAULT_ADDR`, `BITSCAN_TOTP_KEY_REF`, `BITSCAN_VAULT_TOKEN_FILE` ignored; `serve` prints one line naming them (names only) |
| Manager unit | byte-identical to the TS §8.7 block: `LoadCredential=data_key:/etc/bitscan/secrets/data.key`, `Environment=BITSCAN_DATA_KEY_FILE=%d/data_key`; only the manager unit loads it, never migrate or maintain |
| Setup script | `manager` mode makes `data.key` (32 bytes, base64, 0600), prints a back-up-offline line, never replaces an existing key; no openbao mode or option |
| Runbooks | install section 1.2 is the audit sink (old OpenBao section gone), section 5 has the data key block (`base64 -d \| wc -c` prints 32); operations section 3 is "Back up and protect the data key"; section 4 backs the key up apart from the dumps and excludes it from the config archive; one-time OpenBao upgrade subsection in section 1 is never executed by a walk |
| No OpenBao | `manager/bitscan_manager`, `deploy`, `README.md`, `e2e` hold no OpenBao/vault text outside an explicit allow-list |

## Checks

| Check | Type | What | Where / command |
| --- | --- | --- | --- |
| CHK-M12-001 | CODE | round trip: empty, 1 byte, seed, all bytes, 1 MiB; second cipher with the same key; TotpCipher protocol | `mt/test_data_key.py` |
| CHK-M12-002 | CODE | stored format against the spec's construction; independent encrypt read by the cipher; stored value holds no form of the plaintext | `mt/test_data_key.py` |
| CHK-M12-003 | CODE | fresh random nonce on each call (300 values) | `mt/test_data_key.py` |
| CHK-M12-004 | CODE | tamper: every byte flipped, truncated, appended, wrong AAD (5), wrong key, one-bit key, swapped nonce, `v2` prefix | `mt/test_data_key.py` |
| CHK-M12-005 | CODE | `vault:v` values: the OpenBao message, nothing chained | `mt/test_data_key.py` |
| CHK-M12-006 | CODE | malformed values (22 forms), short body, standard alphabet refused, minimum length is a tag failure | `mt/test_data_key.py` |
| CHK-M12-007 | CODE | `parse_data_key`: file forms accepted, first line only, wrong lengths (8), not base64 (16), cipher refuses a bad key, error never quotes the file | `mt/test_data_key.py` |
| CHK-M12-008 | CODE | no key, plaintext or ciphertext in repr, str, exception chain, logs, stdout | `mt/test_data_key.py` |
| CHK-M12-009 | CODE | mutation plants on `auth/data_key.py` (13) | scratch copy, see report |
| CHK-M12-010 | CODE | `load_serve_config`: good key loads into `data_key` (SecretStr); missing variable, missing file, directory, 8 bad contents name `BITSCAN_DATA_KEY_FILE`; plain look-alike not read; the three vault fields gone | `mt/test_data_key.py`, `mt/test_config.py` |
| CHK-M12-011 | CODE | leftover vault variables: loader ignores them; `serve_main` exits 2 on a bad key and prints one warning with names only; no warning without them; `serve` reads only the serve variables plus the three probed names | `mt/test_data_key.py`, `mt/test_cli.py` |
| CHK-M12-012 | APP | real `serve` subprocess: 4 bad key files exit 2 before binding, no content echoed; leftover variables start with one warning and no values; missing variable exits 2 | `mt/test_serve_linux.py` |
| CHK-M12-013 | APP | cipher failure -> 503 and no state change: TOTP sign-in (`mt/test_login_pg.py`), enrol confirm and replacement start (`mt/test_totp_enrol.py`), kubeconfig upload and replace (`mt/test_kubeconfigs_api_pg.py`), kubeconfig fetch with a wrong key or `vault:` value (`mt/test_clustermax_jobs_api_pg.py`); stored kubeconfig = spec construction | those files |
| CHK-M12-014 | APP | no canary (key, seed, ciphertext, kubeconfig) in logs, audit, responses over the real serve flows | `mt/test_security_m2.py`, `mt/test_security_m3.py`, `mt/test_security_m5.py`, `mt/test_readme_walk_linux.py`, `mt/test_readme_m5_walk_linux.py`, `mt/test_readme_m7_walk_linux.py` |
| CHK-M12-015 | CODE | frozen-file pins: `auth/vault.py` gone, `auth/data_key.py` new, `login.py` and `totp_enrol.py` re-pinned; no stray file in `auth/` | `mt/test_security_m11.py` |
| CHK-M12-016 | CODE | `ServeLifecycle` without a cipher: order of start and stop | `mt/test_catalog_service_pg.py`, `mt/test_retention_wiring.py`, `mt/test_scheduler_runner.py` |
| CHK-M12-017 | CODE | other users of the doubles (`Cipher`, `FakeCipher`) still pass: users, tokens, health, runtime, auth dependencies, CLI | affected-file run, then the full suite |
| CHK-M12-020 | APP | install walk section 5: the data key block as written; prints only 32; `data.key` 0600, one line | `e2e/m6/manager_walk.py` (systemd container) |
| CHK-M12-021 | APP | restart the manager, sign in with password and TOTP code (seed decrypted with the file key) | `e2e/m6/manager_walk.py` + `mgr_api.py signin` |
| CHK-M12-022 | APP | operations section 4 data key backup block: encrypted, decrypts to the key, no dump or base backup holds the key | `e2e/m6/ops_backup.py` |
| CHK-M12-023 | APP | operations section 3: a data.key that does not match -> TOTP sign-in 503, manager ready; original key restored -> 200 | `e2e/m6/ops_walk.sh datakey` |
| CHK-M12-024 | APP | host: only the manager unit loads `data_key`; environment holds `BITSCAN_DATA_KEY_FILE` and no vault variable; credentials folder; `data.key` 32 bytes | `deploy/tests/check_manager_host.sh` |
| CHK-M12-025 | CODE | the unit equals the TS §8.7 block | `deploy/tests/check_units_verbatim.py manager` |
| CHK-M12-030 | CODE | `ruff check manager && ruff format --check manager` | repo root |
| CHK-M12-031 | CODE | `mypy --strict manager` | repo root |
| CHK-M12-032 | CODE | `pip install --require-hashes -r manager/requirements-dev.txt` (includes `cryptography`) | venv build |
| CHK-M12-033 | APP | full `pytest manager/tests` with coverage gate 85 % on `services/` | `cd manager && pytest -n 4 --cov=bitscan_manager/services --cov-fail-under=85` |
| CHK-M12-034 | CODE | `systemd-analyze verify deploy/systemd/*` (only "not executable" accepted) | repo root |
| CHK-M12-040 | CODE | no OpenBao/vault text outside the allow-list; stale allow-list entries fail; planted mention red | `deploy/tests/check_no_openbao.py` |
| CHK-M12-041 | CODE | `bash -n deploy/scripts/bitscan-setup.sh` | `deploy/tests/test_setup_data_key.sh` |
| CHK-M12-042 | CODE | `make_data_key`: new key 32 bytes, one line, 0600 under umask 022, info line, key not printed, fresh each time | `deploy/tests/test_setup_data_key.sh` |
| CHK-M12-043 | CODE | existing valid key kept byte for byte | same |
| CHK-M12-044 | CODE | text, short, long, blank, spaces refused with "not overwriting", unchanged, not echoed | same |
| CHK-M12-045 | CODE | no openbao mode, option or usage text | same |
| CHK-M12-046 | CODE | runbook text rules (no secret on a command line, `bash -n` of 98 sh blocks), relative links, Bootstrap block | `check_runbook_text.py`, `check_md_links.py`, `check_runbook_bootstrap.py` |
| CHK-M12-047 | APP | installed wheel: serve starts with a data key; bad key exits 2; leftover variables warn once | `deploy/tests/test_manager_wheel.sh` (root, PostgreSQL 16) |
| CHK-M12-050 | APP | upgrade walk of operations section 1 "one-time" subsection on a manager of the previous release: before reset TOTP sign-in 503; after reset everything works; renewal timer gone | NOT RUN unless an OpenBao release host exists; the walk's `blk` helper stops before the subsection |
| CHK-M12-051 | APP | nightly `e2e.yml` with compat-a and compat-b | CI only |
