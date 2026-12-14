# Review: TASK-267, TASK-268, TASK-269 (REQ-295, data key replaces OpenBao in deploy and docs)

Reviewer: reviewer-deploy. Round 1. Spec: TS §8.6 "Data key", §8.7 manager unit. Files: the impl report list (unit, `bitscan-setup.sh`, `manager-install.md`, `manager-operations.md`, `README.md`).

- TASK-267 (unit, `bitscan-setup.sh`): Verdict: APPROVED
- TASK-268 (`manager-install.md`): Verdict: APPROVED
- TASK-269 (`manager-operations.md`, `README.md`): Verdict: APPROVED (round 2; round 1 was CHANGES_REQUESTED for finding 1)

## Checked

- Unit: `bitscan-manager.service` is a verbatim substring of the TS §8.7 block; `check_units_verbatim.py` prints IDENTICAL for every unit; the diff is only the two data_key lines. `systemd-analyze verify` as written reports only "not executable" for `/usr/bin/bitscan-manager` (plus WSL mount-mode notices). Migrate/maintain units and the other units are untouched; the manager still never loads `migrate_dsn`.
- `bitscan-setup.sh`: `bash -n` OK; no OpenBao option, mode, URL or file remains. I ran `make_data_key` in a temp dir: new file mode 600, one line; second call leaves it byte-identical; a non-key file is refused with "not overwriting". The key goes straight from `head | base64` into a file under `umask 077` (set at L24) and `chmod 0600`, with no command line, environment value or log text containing it (the info line prints only the path). Re-run behaviour (keep a valid key, refuse junk) is a reasonable reading of "never overwritten" for a mode documented as re-runnable; accepted.
- `manager-install.md`: sections 1.1/1.2 and every cross-reference (L19, 42, 61, 132, 261, 265, 374; README; `manager-by-ip.md`; `manager-operations.md`) are consistent after the renumbering. The CA-store commands moved into 1.2 are correct. The data-key block puts no secret on a command line; `tee` goes to `/dev/null`; the size check prints only `32`. The tester walked it (72/74 per the M12 report).
- Owner decisions: no signing, approval workflow, remote channel or unit weakening introduced. Leftover wording: only the upgrade subsection (ops L54-103), the README data-key paragraph, the 0.6.0 compatibility paragraph and migration m0008. `deploy/scripts`, `deploy/debian`, the other runbooks and `README.md` otherwise have no OpenBao or vault text.
- OpenBao commands (from memory in the impl report) match the OpenBao/Vault CLI: `bao list auth/token/accessors`, `bao token lookup -accessor <a>` (output shows the role), `bao token revoke -accessor <a>`, `bao write transit/keys/<key>/config deletion_allowed=true`, `bao delete transit/keys/<key>`. The order is safe: new key made and backed up first, env cleaned, new unit and manager up, TOTP and kubeconfigs reset, renewal timer removed, token file deleted, then OpenBao cleanup last and irreversible, with the warning. `users reset-totp`, the `app_user.username` / `totp_secret_enc` columns, and the Kubeconfigs **Replace** screen exist.
- Backups: the config tar excludes `secrets/data.key`; the key has its own gpg copy that is "offline, apart from every dump"; section 3 says there is no rotation and does not promise one.
- README env table, start-up error text and data-key paragraph match `config/startup.py` (`data_key_file`) and `auth/data_key.py` (`parse_data_key`: first line, strict base64, exactly 32 bytes; exit 2 naming the variable).

## Findings

1. **should-fix (TASK-269)** `deploy/runbooks/manager-operations.md:84` (upgrade step 6, kubeconfig re-upload). TS §8.6 says a kubeconfig fetch that fails to decrypt still uses up the job's one allowed fetch, so after the kubeconfig is replaced the scan must be queued again. The step says only to press **Replace**. Fix: add one sentence to step 6, for example "A scan queued before the kubeconfig was replaced has already used its one fetch and fails; queue it again after **Replace**."
2. **nit (TASK-269)** `manager-operations.md:61` and `manager-install.md` section 5 key block: both begin with a command that empties `data.key` (`install ... /dev/null`, or the loop) and then `tee` over it. Re-running an interrupted upgrade or the section would destroy a key already in use. Optional fix: guard the key generation with `sudo test -s /etc/bitscan/secrets/data.key` and stop with a message if it is non-empty. The existing "run once" and "don't generate again" warnings are the only guard today.
3. **nit (TASK-269)** `manager-operations.md:126-127` (section 3 "If it is lost... Recovery: restore the key from your backup"): gives no command. Add the restore (`sudo gpg --decrypt` into a file created with `install -m 0600`, then restart) so the mode and owner come out right.
4. **nit (TASK-267)** `deploy/scripts/bitscan-setup.sh:8` header: the manager mode still says "runbook 1.2-11"; sections 1.x no longer apply to it (the audit sink is 1.2, the manager is 2-11). Also the existing-key check at L232 decodes the whole file whereas the manager reads only the first line, so a two-line file passes the script but a file whose first line is bad would not. Harmless; align if touched again.
5. **nit (tester, not impl)** `python3 -I deploy/tests/check_no_openbao.py .` currently exits FAIL with 9 findings, all in the new `deploy/tests/test_setup_data_key.sh` (L11, 70-79: it names `openbao` to assert absence). Add it to the checker's allow-list.

## Release checklist (not a finding)

`manager-operations.md:43`, the 0.6.0 Compatibility paragraph, still says "Its kubeconfigs are encrypted with the vault key used for TOTP seeds." It is stale for the next release; the release step must rewrite it.

## Next

Impl-deploy: apply finding 1 (and optionally 2-4); I will re-review TASK-269. TASK-267 and TASK-268 REVIEW can be marked completed.

## Round 2

Findings 1-4 re-checked in the working tree: step 6 now says a scan queued before Replace has used its one fetch and must be queued again; the key blocks in install section 5 and ops step 1 are guarded by `sudo test -s` and the `wc -c` check still prints 32; ops section 3 has a restore block (0600 file, `gpg --decrypt` piped to `tee`, restart, size check); the script header says runbook 2-11 and `make_data_key` reads only the first line; `bash -n` OK. All verdicts APPROVED. Finding 5 stays with the tester; the L43 rewrite stays a release-checklist item.
