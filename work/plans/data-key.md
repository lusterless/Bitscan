# Plan: replace OpenBao with a local data key

Source: `/root/.claude/plans/leave-out-2-plan-happy-gizmo.md` (approved 2026-12-14). Decision: `work/decisions.md` 2026-12-14.

REQ-293 DataKeyCipher (AES-256-GCM, `bitscan:v1:` format, CipherUnavailable, 503 fail-closed) - TS §8.6 Data key
REQ-294 Start-up config `BITSCAN_DATA_KEY_FILE`; vault code and variables removed - TS §8.6
REQ-295 Deploy, runbooks and README use `data.key`; upgrade steps from an OpenBao release - TS §8.7

TASK-264 A: auth/data_key.py + cryptography dependency + locks (REQ-293)
TASK-265 B: config/startup.py, cli/serve.py, app.py, totp_enrol.py; delete auth/vault.py (REQ-293, REQ-294)
TASK-266 C: vault wording in docstrings and comments (REQ-294)
TASK-267 D: manager unit and bitscan-setup.sh (REQ-295)
TASK-268 E: manager-install.md (REQ-295)
TASK-269 F: manager-operations.md, README.md, changelog note (REQ-295)
Each as IMPL, TEST, REVIEW. Auth area (A, B): two approvals (TS §8.2).
