#!/bin/bash
# Connecting with only an address (TS 3.1, 3.2 Transport; owner decision
# 2026-12-26). Runs functions cut out of the scripts as written, in a scratch
# folder: postinst's check_url, and bitscan-setup.sh's self-signed certificate
# and agent options. Needs openssl; no root, no systemd, no network.
#
#   test_connect_by_ip.sh [REPO_ROOT]
set -u
ROOT=${1:-$(cd "$(dirname "$0")/../.." && pwd)}
P=$ROOT/deploy/debian/postinst S=$ROOT/deploy/scripts/bitscan-setup.sh
pass=0 fail=0
is() { if [ "$1" = "$2" ]; then pass=$((pass + 1)); echo "PASS $3"; else fail=$((fail + 1)); echo "FAIL $3: got '$1', want '$2'"; fi; }
W=$(mktemp -d /tmp/connectip.XXXXXX)
trap 'rm -rf "$W"' EXIT
cut_fn() { sed -n "/^$2() {/,/^}/p" "$1"; }

{ cut_fn "$P" fail; cut_fn "$P" unsafe; cut_fn "$P" check_url; cut_fn "$P" add_port
  echo 'set -e; URL=$1; check_url; printf "%s" "$URL"'; } >"$W/url.sh"
url() { sh "$W/url.sh" "$1" 2>/dev/null || printf refused; }
is "$(url 10.0.0.5)" https://10.0.0.5:8443 "bare IP"
is "$(url 10.0.0.5:9443)" https://10.0.0.5:9443 "IP and port"
is "$(url mgr.example)" https://mgr.example:8443 "bare name"
is "$(url '[fd00::5]')" 'https://[fd00::5]:8443' "bare IPv6"
is "$(url '[fd00::5]:9443')" 'https://[fd00::5]:9443' "IPv6 and port"
is "$(url https://mgr.example)" https://mgr.example "a full URL is unchanged"
for bad in http://10.0.0.5 ftp://x https:// 10.0.0.5: 10.0.0.5:0 10.0.0.5:65536 10.0.0.5:999999 \
    10.0.0.5:84a 10.0.0.5:1:2 10.0.0.5/x a@b fd00::5 '[]' '[10.0.0.5]' '[dead]' '[:]' '[fd00::5' '[x]' '[::1]x' -x '10.0.0.5 ' '$(id)' "a'b" ''; do
    is "$(url "$bad")" refused "refused: '$bad'"
done

{ sed -n '/^die() /p;/^info() /p;/^is_ip() /p;/^spki_sha256() /p' "$S"; cut_fn "$S" make_self_signed; cut_fn "$S" check_key_kept; cut_fn "$S" check_sink_trust; cut_fn "$S" check_agent_yaml; sed -n '/^before_0_8() /p' "$S"; } >"$W/cert.sh"
sed -i '1i PROG=t; set -euo pipefail; umask 077' "$W/cert.sh"
mk() { bash -c '. "$1"; make_self_signed "$2" "$3" "$4"' _ "$W/cert.sh" "$1" "$2" "$3"; }
key() { bash -c '. "$1"; spki_sha256 <"$2"' _ "$W/cert.sh" "$1"; }
mk 10.0.0.5 "$W/c1" "$W/k"; is $? 0 "certificate for an IP address"
is "$(openssl x509 -in "$W/c1" -noout -checkip 10.0.0.5 | grep -c 'does match')" 1 "it is valid for the IP address"
is "$(openssl verify -CAfile "$W/c1" "$W/c1" 2>&1)" "$W/c1: OK" "it verifies against itself"
is "$(stat -c %a "$W/k")" 600 "the key has mode 600"
mk mgr.example "$W/c2" "$W/k"
is "$(openssl x509 -in "$W/c2" -noout -checkhost mgr.example | grep -c 'does match')" 1 "certificate for a DNS name"
is "$(key "$W/c1")" "$(key "$W/c2")" "a new certificate keeps the existing key"

# a certificate from a CA: the same key passes, another key stops the script
kept() { bash -c '. "$1"; check_key_kept "$2" "$3" "$4"' _ "$W/cert.sh" "$1" "$2" "$3" >/dev/null 2>&1; echo $?; }
mk other.example "$W/c3" "$W/k3"
is "$(kept "$W/c1" "$W/c2" "")" 0 "replacing the certificate with the same key is allowed"
is "$(kept "$W/c1" "$W/c3" "")" 1 "replacing the key is refused"
is "$(kept "$W/c1" "$W/c3" yes)" 0 "replacing the key with --replace-key is allowed"
is "$(kept "$W/none" "$W/c3" "")" 0 "a first install has no key to keep"

# manager mode stops when the installed manager would refuse the sink
trust() { bash -c '. "$1"; TLS_VERIFIED=$2 TLS_KEY=$3; check_sink_trust "$4" Sink.example:6514' _ "$W/cert.sh" "$1" "$2" "$W/q" >/dev/null 2>&1; echo $?; }
mkdir "$W/q"
is "$(trust "" aa)" 0 "sink: a new manager accepts any key"
echo 5 >"$W/q/acked.json"
is "$(trust "" aa)" 1 "sink: an upgraded manager needs a certificate that verifies"
is "$(trust yes aa)" 0 "sink: an upgraded manager accepts one that verifies"
: >"$W/q/sink-trust"
is "$(trust "" aa)" 0 "sink: an emptied trust file accepts a new key"
echo "sink.example:6514 aa" >"$W/q/sink-trust"
is "$(trust "" aa)" 0 "sink: the recorded key is accepted"
is "$(trust yes bb)" 1 "sink: another key is refused"
echo "sink.example:6514 system-ca" >"$W/q/sink-trust"
is "$(trust "" aa)" 1 "sink: one that verified must still verify"
echo "other.example:6514 aa" >"$W/q/sink-trust"
is "$(trust "" bb)" 0 "sink: another address starts over"

yaml() { bash -c '. "$1"; AGENT_YAML=$2; check_agent_yaml "$3" "$4"' _ "$W/cert.sh" "$W/agent.yaml" "$1" "$2" >/dev/null 2>&1; echo $?; }
printf "manager_url: 'https://10.0.0.5:8443'\nca_file: \"\"   # none\n" >"$W/agent.yaml"
is "$(yaml manager_url https://10.0.0.5:8443)" 0 "installed agent: the same address passes"
is "$(yaml manager_url https://10.0.0.6:8443)" 1 "installed agent: another address stops"
is "$(yaml ca_file "")" 0 "installed agent: an empty value with a comment is read"
if command -v dpkg >/dev/null; then
    for v in 0.7.0 0.7.0-1 0.8.0 0.8.0-1 0.8.0~rc1-1 0.10.0; do
        case $v in 0.7*) want=0 ;; *) want=1 ;; esac
        bash -c '. "$1"; before_0_8 "$2"' _ "$W/cert.sh" "$v"; is $? $want "before_0_8 $v"
    done
fi

# an unknown name gives an empty answer, and does not end the script
v4() { bash -c 'set -euo pipefail; . "$1"; r="$(resolve_v4 "$2")"; echo "r=$r"' _ "$W/v4.sh" "$1" 2>&1; }
sed -n '/^resolve_v4() /p' "$S" >"$W/v4.sh"
is "$(v4 mgr.nodns.invalid)" "r=" "an unknown manager name reaches the --manager-ip step"
is "$(v4 127.0.0.1)" "r=127.0.0.1" "a known one resolves"

# apt remove keeps agent.yaml: install.env then holds only the token, but the package is installed again
sed -n '/^pkg_installed() {/,/^}/p' "$S" | sed 's/dpkg-query -W/dpkg-query/' >"$W/pkg.sh"
state() { bash -c '. "$1"; AGENT_YAML=$2; st=$3; dpkg-query() { echo "$st"; }; pkg_installed' _ "$W/pkg.sh" "$W/$1" "$2"; echo $?; }
is "$(state agent.yaml "install ok installed")" 0 "installed package: re-enrol"
is "$(state agent.yaml "deinstall ok config-files")" 1 "removed package: install again"
is "$(state agent.yaml "install ok half-configured")" 1 "half-configured package: install again"
is "$(state none "install ok installed")" 1 "no agent.yaml: first install"

bash "$S" ca --dir "$W/lab" 10.0.0.5 mgr.example >/dev/null 2>&1; is $? 0 "ca mode issues for an IP address and a name"
is "$(openssl x509 -in "$W/lab/10.0.0.5.crt" -noout -checkip 10.0.0.5 | grep -c 'does match')" 1 "its IP certificate is valid for the IP address"

# upgrade-webui.sh and the runbooks check the manager with its own certificate
if command -v curl >/dev/null && command -v python3 >/dev/null; then
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc -keyout "$W/cak" -out "$W/ca" -subj /CN=ca 2>/dev/null
    openssl req -new -key "$W/k" -subj /CN=m 2>/dev/null | openssl x509 -req -CA "$W/ca" -CAkey "$W/cak" -CAcreateserial \
        -extfile <(echo subjectAltName=IP:10.0.0.5) -out "$W/c4" 2>/dev/null
    for c in c1 c4; do
        python3 -I - "$W/$c" "$W/k" "$W/port" <<'PY' &
import http.server, ssl, sys
class H(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(204); self.end_headers()
    def log_message(self, *a): pass
s = http.server.HTTPServer(("127.0.0.1", 0), H)
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(sys.argv[1], sys.argv[2])
s.socket = c.wrap_socket(s.socket, server_side=True)
open(sys.argv[3], "w").write(str(s.server_port))
s.timeout = 10
s.handle_request()
PY
        for _ in $(seq 50); do [ -s "$W/port" ] && break; sleep 0.1; done
        is "$(curl -s -m 8 -o /dev/null -w '%{http_code}' --cacert "$W/$c" --connect-to "10.0.0.5:8443:127.0.0.1:$(cat "$W/port")" https://10.0.0.5:8443/)" 204 "curl trusts the installed certificate alone ($c: $([ $c = c1 ] && echo self-signed || echo CA-signed))"
        wait; rm -f "$W/port"
    done
fi

agent() { bash "$W/agent.sh" "$@" 2>&1 | tail -1; }
sed -e 's/^need_root() .*/need_root() { :; }/' -e 's/^    step "Host checks"$/    echo "url=$url"; exit 0/' "$S" >"$W/agent.sh"
is "$(agent agent --host 10.0.0.5 --release-dir x)" url=https://10.0.0.5:8443 "--host alone uses port 8443"
is "$(agent agent --host 10.0.0.5 --port 9443 --release-dir x)" url=https://10.0.0.5:9443 "--host and --port"
is "$(agent agent --manager-url https://m.example --release-dir x)" url=https://m.example "--manager-url still works"
for bad in "--host 10.0.0.5 --port 0" "--host 10.0.0.5 --port 70000" "--host 10.0.0.5 --port x" "--port 9443" \
    "--host a/b" "--host a --manager-url https://b" "--manager-url http://a"; do
    # shellcheck disable=SC2086 # split on purpose
    case "$(agent agent $bad --release-dir x)" in *"agent: "*) r=refused ;; *) r=accepted ;; esac
    is "$r" refused "refused: $bad"
done

echo "total: $pass passed, $fail failed"
[ "$fail" = 0 ]
