"""No OpenBao or vault left in the product (REQ-293, REQ-294, REQ-295; CHK-M12-040).

Usage: python -I deploy/tests/check_no_openbao.py [REPO_ROOT]

Scans manager/bitscan_manager, deploy, README.md and e2e (the plan's
verification step 5) for `openbao`, `vault`, `BITSCAN_VAULT`, `TOTP_KEY_REF` and
a bare `bao` command, case-insensitive. Every hit must be covered by an entry of
ALLOW below: a file and a regular expression for the lines it may hold (or, for
the one-time upgrade subsection, a range between two headings). An entry that
matches no line is itself a finding, so the list cannot go stale. Also fails if
auth/vault.py or tests/fake_vault.py still exist.

The deliberate leftovers (owner decision 2026-12-14):
- the one-time "upgrading from a release that used OpenBao" subsection of the
  operations runbook, and README's data key paragraph, which names the switch;
- the 0.6.0 Compatibility paragraph of the operations runbook ("vault key"),
  which describes release 0.6.0 and is rewritten at the next release step;
- the manager's own handling of old values (`vault:v` prefix, the OpenBao
  message) and of the three removed variables (ignored, one warning);
- the m0008 migration comment (migrations are forward-only);
- the tests and walks that assert the absence (this file, the host and wheel
  checks, the setup script test, the manager walk).
Exit 0 when clean.
"""

from __future__ import annotations

import re
import sys
from pathlib import Path

ROOTS = ("manager/bitscan_manager", "deploy", "README.md", "e2e")
PATTERN = re.compile(r"openbao|vault|BITSCAN_VAULT|TOTP_KEY_REF|\bbao\b", re.I)
SKIP_SUFFIXES = {".pyc", ".png", ".ico", ".woff", ".woff2", ".whl", ".deb", ".gz"}

OPS = "deploy/runbooks/manager-operations.md"
# (file, line regex or None for "whole file", label)
ALLOW: list[tuple[str, str | None, str]] = [
    ("manager/bitscan_manager/auth/data_key.py", r"_OLD_PREFIX|OpenBao", "old-value prefix and message"),
    ("manager/bitscan_manager/cli/serve.py", r"leftover_vault_vars|ignoring|vault was replaced", "leftover warning"),
    ("manager/bitscan_manager/config/__init__.py", r"leftover_vault_vars", "export"),
    (
        "manager/bitscan_manager/config/startup.py",
        r"LEFTOVER_VAULT_VARS|BITSCAN_VAULT_ADDR|BITSCAN_TOTP_KEY_REF|BITSCAN_VAULT_TOKEN_FILE|leftover_vault_vars|removed OpenBao|removed vault",
        "the three removed variables",
    ),
    ("manager/bitscan_manager/db/migrations/versions/m0008_cluster_audit.py", r"encrypted with a vault key", "forward-only migration comment"),
    (OPS, r"vault key used for TOTP seeds", "0.6.0 Compatibility paragraph (rewritten at the release step)"),
    ("README.md", r"^\*\*Data key\*\*", "data key paragraph names the switch"),
    ("deploy/tests/check_no_openbao.py", None, "this file"),
    ("deploy/tests/check_manager_host.sh", None, "asserts no vault variable on the host"),
    ("deploy/tests/test_manager_wheel.sh", None, "leftover variables are ignored with a warning"),
    ("deploy/tests/test_setup_data_key.sh", None, "asserts the setup script has no openbao mode"),
    ("e2e/m6/manager_walk.py", r"OpenBao|vault variable", "walk text saying there is none"),
    ("e2e/m6/doubles.py", r"OpenBao", "the removed double"),
]
SUBSECTION = (OPS, "### One-time: upgrading from a release that used OpenBao", "## 2. ")


def subsection_lines(root: Path) -> set[int]:
    path, start, stop = SUBSECTION
    lines = (root / path).read_text(encoding="utf-8").split("\n")
    inside: set[int] = set()
    on = False
    for n, line in enumerate(lines, 1):
        if line.startswith(start):
            on = True
        elif on and line.startswith(stop):
            break
        if on:
            inside.add(n)
    return inside


def files(root: Path) -> list[Path]:
    out: list[Path] = []
    for r in ROOTS:
        p = root / r
        if p.is_file():
            out.append(p)
        else:
            out += [f for f in sorted(p.rglob("*")) if f.is_file() and f.suffix not in SKIP_SUFFIXES and "__pycache__" not in f.parts]
    return out


def main() -> int:
    root = Path(sys.argv[1]) if len(sys.argv) > 1 else Path(__file__).resolve().parents[2]
    findings: list[str] = []
    for gone in ("manager/bitscan_manager/auth/vault.py", "manager/tests/fake_vault.py", "manager/tests/test_vault.py"):
        if (root / gone).exists():
            findings.append(f"{gone}: must not exist any more")
    used = [0] * len(ALLOW)
    sub = subsection_lines(root)
    if not sub:
        findings.append(f"{SUBSECTION[0]}: the one-time OpenBao upgrade subsection is missing")
    sub_hits = 0
    for f in files(root):
        rel = f.relative_to(root).as_posix()
        try:
            lines = f.read_text(encoding="utf-8").split("\n")
        except UnicodeDecodeError:
            continue
        for n, line in enumerate(lines, 1):
            if not PATTERN.search(line):
                continue
            if rel == OPS and n in sub:
                sub_hits += 1
                continue
            for i, (path, rx, _label) in enumerate(ALLOW):
                if path == rel and (rx is None or re.search(rx, line)):
                    used[i] += 1
                    break
            else:
                findings.append(f"{rel}:{n}: {line.strip()[:110]}")
    for (path, rx, label), count in zip(ALLOW, used, strict=True):
        if count == 0:
            findings.append(f"stale allow-list entry: {path} {rx!r} ({label}) matches no line")
    if sub and sub_hits == 0:
        findings.append("the upgrade subsection no longer mentions OpenBao")
    for line in findings:
        print(line)
    total = sum(used) + sub_hits
    print("FAIL" if findings else "OK", f"{total} allowed mentions, {len(findings)} findings")
    return 1 if findings else 0


if __name__ == "__main__":
    sys.exit(main())
