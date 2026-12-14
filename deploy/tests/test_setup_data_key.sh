#!/bin/bash
# bitscan-setup.sh and the data key (REQ-295, TASK-267; CHK-M12-041 to -045).
#
#   test_setup_data_key.sh [REPO_ROOT]
#
# Runs make_data_key, cut out of the script as written, in a scratch folder:
# a new file is one base64 line of 32 bytes with mode 0600 and the "back it up
# offline" line is printed; an existing valid key is kept byte for byte (the
# manager mode is safe to run again); anything else in the file stops the
# script without a change and without echoing the content. Also: the script has
# no openbao mode and no OpenBao option, and `bash -n` parses it.
# Needs no root, no systemd. Prints PASS/FAIL per check and a total.
set -u
ROOT=${1:-$(cd "$(dirname "$0")/../.." && pwd)}
S=$ROOT/deploy/scripts/bitscan-setup.sh
pass=0 fail=0
res() { if [ "$2" = 0 ]; then pass=$((pass + 1)); s=PASS; else fail=$((fail + 1)); s=FAIL; fi; printf '%s %s %s :: %s\n' "$s" "$1" "$3" "$(printf '%s' "${4:-}" | tr '\n' '|' | cut -c1-300)"; }
W=$(mktemp -d /tmp/setupkey.XXXXXX)
trap 'rm -rf "$W"' EXIT

bash -n "$S"; res CHK-M12-041 $? "bash -n parses bitscan-setup.sh"

# the function as written, with the script's own die and info
fn=$(sed -n '/^make_data_key() {/,/^}/p' "$S")
[ -n "$fn" ]; res CHK-M12-041 $? "make_data_key is defined in the script"
PROG=bitscan-setup
cat >"$W/harness.sh" <<EOF
PROG=bitscan-setup
$(sed -n '/^info() /p;/^die() /p' "$S")
$fn
make_data_key "\$1"
EOF

# 1. a new key
(umask 022; : >"$W/k1"; chmod 0600 "$W/k1")   # the runbook's empty 0600 file
out=$(bash "$W/harness.sh" "$W/k1" 2>&1); rc=$?
[ "$rc" = 0 ] && [ "$(wc -l <"$W/k1")" = 1 ] && [ "$(base64 -d "$W/k1" | wc -c)" = 32 ] && [ "$(stat -c %a "$W/k1")" = 600 ]
res CHK-M12-042 $? "a new data key: rc 0, one line, 32 bytes, mode 600" "rc=$rc mode=$(stat -c %a "$W/k1") lines=$(wc -l <"$W/k1") bytes=$(base64 -d "$W/k1" | wc -c)"
grep -qi 'back it up offline' <<<"$out" && grep -qi 'apart from database backups' <<<"$out"
res CHK-M12-042 $? "the one info line says to back the key up offline, apart from database backups" "$out"
! grep -qF "$(head -1 "$W/k1")" <<<"$out"
res CHK-M12-042 $? "the key text is not printed" ""

# a missing file (no pre-created one) gets mode 600 as well, even under umask 022
(umask 022; bash "$W/harness.sh" "$W/k2" >/dev/null 2>&1)
[ "$(stat -c %a "$W/k2")" = 600 ]
res CHK-M12-042 $? "a file created by the function has mode 600 under umask 022" "$(stat -c %a "$W/k2")"
! cmp -s "$W/k1" "$W/k2"
res CHK-M12-042 $? "two runs make two different keys" ""

# 2. an existing valid key is kept
cp -p "$W/k1" "$W/k1.before"
out=$(bash "$W/harness.sh" "$W/k1" 2>&1); rc=$?
cmp -s "$W/k1" "$W/k1.before" && [ "$rc" = 0 ] && grep -qi 'keeping' <<<"$out"
res CHK-M12-043 $? "an existing valid key is kept byte for byte, rc 0" "rc=$rc $out"

# 3. anything else is refused, unchanged, not echoed
junk() { # junk NAME CONTENT
    printf '%b' "$2" >"$W/$1"; chmod 0600 "$W/$1"; cp -p "$W/$1" "$W/$1.before"
    out=$(bash "$W/harness.sh" "$W/$1" 2>&1); rc=$?
    [ "$rc" != 0 ] && cmp -s "$W/$1" "$W/$1.before" && grep -q 'not overwriting' <<<"$out" && ! grep -qF "$2" <<<"$out"
    res CHK-M12-044 $? "a file holding $1 is refused with 'not overwriting', unchanged, content not echoed" "rc=$rc $out"
}
junk text 'CANARY-not-a-key\n'
junk short "$(head -c 16 /dev/urandom | base64)\n"
junk long "$(head -c 33 /dev/urandom | base64)\n"
junk blank '\n'
junk spaces '   \n'

# 4. no OpenBao in the script
! grep -qiE 'openbao|vault|\bbao\b|renew' "$S"
res CHK-M12-045 $? "bitscan-setup.sh holds no openbao, vault, bao or renew text" "$(grep -niE 'openbao|vault|\bbao\b|renew' "$S" | head -3)"
out=$(bash "$S" openbao 2>&1); rc=$?
[ "$rc" != 0 ] && ! grep -qi 'openbao' <<<"${out//openbao: /}" ; res CHK-M12-045 $? "the 'openbao' mode no longer exists (non-zero exit)" "rc=$rc $(head -2 <<<"$out")"
out=$(bash "$S" 2>&1 || true)
! grep -qiE 'vault|bao' <<<"$out"; res CHK-M12-045 $? "the usage text names no OpenBao" "$(head -3 <<<"$out")"
out=$(bash "$S" manager --help 2>&1 || true)
! grep -qiE 'vault|bao|totp-key' <<<"$out" && grep -q -- '--sink' <<<"$out"
res CHK-M12-045 $? "manager --help lists no vault option" "$(grep -iE 'vault|bao|totp' <<<"$out" | head -2)"

echo "test_setup_data_key: $pass/$((pass + fail)) passed, $fail failed"
[ "$fail" = 0 ]
