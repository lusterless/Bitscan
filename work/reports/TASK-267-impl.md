# TASK-267, TASK-268, TASK-269 IMPL report (REQ-295: data key replaces OpenBao in deploy and docs)

Spec: TS §8.6 (Data key), §8.7 (manager unit). Plan: `work/plans/data-key.md`.

## Files changed

| Task | File |
| --- | --- |
| 267 | `deploy/systemd/bitscan-manager.service` |
| 267 | `deploy/scripts/bitscan-setup.sh` |
| 268 | `deploy/runbooks/manager-install.md` |
| 269 | `deploy/runbooks/manager-operations.md` |
| 269 | `README.md` |

Nothing else changed. No test, spec, `.claude/`, `e2e/`, `manager/` or changelog edits.

## What changed

**TASK-267.** The unit differs from the previous file in exactly two lines: `LoadCredential=data_key:/etc/bitscan/secrets/data.key` and `Environment=BITSCAN_DATA_KEY_FILE=%d/data_key`. The whole file is byte-identical to the unit block in TS §8.7 (checked with a script).

`bitscan-setup.sh`:
- Removed `mode_openbao`, `vault_hdr`, `check_vault_token`, the `openbao` dispatch entry, the OpenBao TLS step, the token check, the token-renewal timer step, the options `--vault-addr`, `--vault-ca`, `--vault-token-file`, `--totp-key`, the two `BITSCAN_VAULT_*`/`TOTP_KEY_REF` lines written to `manager.env`, and `vault.token` from the secrets loop. Header, usage text and `ca` example no longer mention OpenBao; modes are renumbered (ca, sink, manager, agent) and the bare-invocation usage prints `sed -n '2,21p'`.
- New `make_data_key` (called from the `manager` mode's secrets step): `head -c 32 /dev/urandom | base64` into `/etc/bitscan/secrets/data.key` (umask 077, then chmod 0600), then one info line: back the key up offline, apart from database backups, because losing it loses every TOTP seed and kubeconfig.
- Existing key: see Decisions.

**TASK-268 (`manager-install.md`).** OpenBao removed from the intro and the section 1 prerequisites; old section 1.2 deleted and 1.3 renumbered to 1.2; every cross-reference fixed (lines 19, 42, 71, 261, 265, 374). The old 1.3 told readers to add a private CA "as in section 1.2" (the OpenBao section held those commands), so the two CA-store commands are now inline in the audit sink section. Section 5: `data.key` in the secrets loop; the three-line OpenBao part of `manager.env` and its explanatory sentence removed; OpenBao token creation, token check and the renewal-timer block removed; new **Data key** step (generate with `tee` to `/dev/null`, so the key is never shown; `sudo base64 -d … | wc -c` must print 32; backup warning). Section 10: "This needs OpenBao" removed. Cross-references from `manager-by-ip.md` and the README point to "section 1" and "section 5", which still exist; README's link to section 1.2 was replaced.

**TASK-269 (`manager-operations.md`).** Section 1 has a new subsection "One-time: upgrading from a release that used OpenBao" with the eight steps in the requested order. Section 3 is now "Back up and protect the data key" (what it protects, root 0600, back up apart from every dump and never in the same archive, what losing it means, no rotation in v1). Section 4: the config-and-secrets tar now excludes `secrets/data.key`, and a new paragraph and command back the key up separately (gpg-encrypted, moved offline). Section 5: the renew timer and its three files are no longer in the removal commands, the "revoke the manager's OpenBao token" sentence is gone, and a note says removal deletes `data.key` and that its offline copies should be destroyed with the database backups.

**README.md.** Line 34 (ops description), the env table (three rows replaced by `BITSCAN_DATA_KEY_FILE`), the start-up errors bullet (missing or invalid key file exits 2; OpenBao sentence removed), the OpenBao paragraph replaced by a data-key paragraph, and line 727 (e2e description said "test stand-ins for OpenBao and the audit sink"; now only the audit sink).

## Commands run and results

- `bash -n deploy/scripts/bitscan-setup.sh`: OK. `shellcheck`: not installed, not run.
- `bash deploy/scripts/bitscan-setup.sh` (usage) and `manager --help`: print correctly, no OpenBao text.
- `make_data_key` exercised in a temp directory: new file mode 600, one line, decodes to 32 bytes; a second call leaves the file byte-identical; a file with junk content is refused with an error.
- `systemd-analyze verify deploy/systemd/bitscan-manager.service`: only "not executable" for `/usr/bin/bitscan-manager` (plus WSL mount permission notices about the file mode, which come from the Windows mount, not the unit).
- Unit vs TS §8.7 block: identical.
- `grep -rn -i "openbao\|vault\|bao \|BITSCAN_VAULT\|TOTP_KEY_REF" deploy/ README.md --exclude-dir=tests` leaves only:
  - `manager-operations.md` section 1 subsection (lines 54-103): deliberate upgrade steps.
  - `manager-operations.md` line 43, the 0.6.0 **Compatibility** paragraph: "Its kubeconfigs are encrypted with the vault key used for TOTP seeds." It describes 0.6.0 and is rewritten at the release step (ops section 7), so I left it. It becomes wrong for the next release; the release-notes task must replace it.
  - `README.md` line 203: the data-key paragraph's mention of the switch from OpenBao.
  - `deploy/tests/` (not scanned, tester's).

## Decisions and things to know

1. **Re-running `manager` mode with an existing key.** The task said "refuses to overwrite an existing non-empty file (same refusal style as the old `--token-out` check)". The `manager` mode documents itself as safe to run again (secrets already set are kept), and a `die` there would stop every re-run half-way. So an existing non-empty key is never overwritten: if it decodes to exactly 32 bytes it is kept with an info line and the run continues; if it holds anything else the script dies with "not overwriting". If you want a hard refusal on any non-empty file, it is a one-line change in `make_data_key`.
2. **Three variables.** Only `BITSCAN_VAULT_ADDR` and `BITSCAN_TOTP_KEY_REF` were ever in `manager.env`; `BITSCAN_VAULT_TOKEN_FILE` was set by the old unit. The upgrade step says that, and tells the operator to remove the two from `manager.env`.
3. **"Reset every other user: Users page".** The web UI has no Users screen with a TOTP reset (the API supports it, `PATCH /users/{id}`, but the web has no screen). The runbook uses the CLI for every user and lists the users with TOTP through a `psql` query on `app_user.totp_secret_enc`.
4. **Kubeconfig replacement** is described through the existing **Kubeconfigs** screen's **Replace** button.
5. **Retiring the Transit key** uses `bao write transit/keys/bitscan-totp/config deletion_allowed=true` then `bao delete …`; locating the token to revoke uses `bao list auth/token/accessors` and `bao token lookup -accessor`. These OpenBao commands are from memory of the Vault API and were not run here.
6. Release note wording, version bumps and `deploy/debian/changelog` untouched, as asked.

## For the tester

- `deploy/tests/` and `e2e/` still hold OpenBao references and checks (`check_units_verbatim.py` compares against the spec unit and should now pass; any check on `bitscan-setup.sh openbao`, `vault.token`, the renew timer, or the runbook section numbers 1.2/1.3 needs updating).
- The e2e install walk extracts blocks from `manager-install.md`: section 5 now has a data-key block (`head … | sudo tee …data.key`, then `base64 -d | wc -c`) in place of the OpenBao token blocks; the CA-store commands moved into section 1.2 (sink).
- Ops section 1 contains blocks that must not be executed by a walk (upgrade-from-OpenBao steps, `bao` commands).

## r1 (reviewer findings 1-4, TASK-269 and TASK-267 nits)

Files: `deploy/runbooks/manager-operations.md`, `deploy/runbooks/manager-install.md`, `deploy/scripts/bitscan-setup.sh`. The 0.6.0 Compatibility paragraph (ops L43) is untouched.

1. Ops upgrade step 6: added that a scan queued before its kubeconfig was replaced has already used its one fetch and fails, so queue it again after **Replace**.
2. Key generation is guarded. Install section 5 and ops upgrade step 1 now run `if sudo test -s /etc/bitscan/secrets/data.key; then echo "data.key already exists; do not generate it again"; else … generate … ; fi`, then the unchanged `sudo base64 -d /etc/bitscan/secrets/data.key | wc -c`, which still prints `32`. The ops block creates the empty 0600 file inside the `else`; the install block relies on the empty file made by the section 5 loop. No `false` or `exit`, so the block is safe to paste into a shell. The sentence after the install block now says "the last command must print `32`" (it was "the second").
3. Ops section 3 "If it is lost": added the restore block (`install … /dev/null` for a 0600 root file, `sudo gpg --decrypt <backup> | sudo tee …data.key >/dev/null`, `systemctl restart bitscan-manager`, the `wc -c` check printing 32).
4. `bitscan-setup.sh`: header and section comment now say "runbook 2-11" for the manager mode; the existing-key check reads only the first line (`head -n 1 "$file" | base64 -d | wc -c`), like the manager.

Checks: `bash -n` OK; `deploy/tests/test_setup_data_key.sh` 17/17; a two-line file whose first line is a valid key is kept, and a bad first line is refused. `python3 -I deploy/tests/check_no_openbao.py .` still fails with the 9 findings in the tester's `test_setup_data_key.sh` (finding 5, the tester's allow-list).

For the tester: the walked blocks changed in manager-install.md section 5 (the `if` guard around generation) and ops upgrade step 1 and section 3 (new restore block). Output of the size check is still `32`.
