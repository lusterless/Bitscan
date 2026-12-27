#!/usr/bin/env bash
# Sets up a Bitscan manager and what it depends on, following
# deploy/runbooks/manager-install.md (TS §8.6, §8.7). Run the modes in order:
#
#   1. ca       (admin workstation)  optional: lab CA and certificates   runbook 1.1
#   2. sink     (sink host, root)    rsyslog receiver over TLS            runbook 1.2
#   3. manager  (manager host, root) checks the sink, then installs
#                                    PostgreSQL, secrets, software, units runbook 2-11
#   4. agent    (each agent host, root) checks the manager over TLS, then
#                                    installs and enrols the agent        agent-install.md
#
# No CA is needed: sink and manager make self-signed certificates when none are
# given. Agents accept any manager certificate and store none, unless --pin or
# --ca is given; the manager records the sink's key it meets first (TS §3.2,
# §5.3). All connections use TLS. --ca and --sink-ca are optional.
#
# No password, token or DSN is ever put on a command line or in the
# environment: database passwords are generated here and written straight into
# the 0600 DSN files, PostgreSQL receives only their SCRAM verifiers, and the
# data key is generated straight into its 0600 file.
#
# Usage: bitscan-setup.sh <mode> [options]; bitscan-setup.sh <mode> --help

set -euo pipefail
umask 077
# Git Bash on an admin workstation would rewrite -subj "/CN=..." as a path
export MSYS_NO_PATHCONV=1

PROG="${0##*/}"
step() { printf '\n==> %s\n' "$*"; }
info() { printf '    %s\n' "$*"; }
die() { printf '%s: %s\n' "$PROG" "$*" >&2; exit 1; }
need_root() { [ "$(id -u)" -eq 0 ] || die "run this mode as root (sudo $0 $MODE ...)"; }
need_file() { [ -s "$1" ] || die "$2: $1 is missing or empty"; }
need_cmd() { command -v "$1" >/dev/null 2>&1 || die "$1 is not installed"; }

# host and port of a URL; $2 is the default port
url_host_port() {
    local rest="${1#*://}"
    rest="${rest%%/*}"
    case "$rest" in
        *:*) printf '%s %s\n' "${rest%%:*}" "${rest##*:}" ;;
        *) printf '%s %s\n' "$rest" "$2" ;;
    esac
}

# first IPv4 address of a name, or nothing; getent fails for an unknown name
resolve_v4() { { getent ahostsv4 "$1" || true; } | awk 'NR == 1 {print $1}'; }

is_ip() { [[ "$1" =~ ^[0-9]+(\.[0-9]+){3}$ ]]; }

# self-signed certificate for $1 (DNS name or IP address) into $2 (cert) and
# $3 (key); an existing key is kept, so agents with a key pin stay connected
make_self_signed() {
    local san="DNS:$1"
    if is_ip "$1"; then san="IP:$1"; fi
    if [ ! -s "$3" ]; then
        openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:prime256v1 2>/dev/null >"$3"
    fi
    openssl req -x509 -new -key "$3" -days 3650 -subj "/CN=bitscan" \
        -addext "subjectAltName=$san" -addext "basicConstraints=critical,CA:FALSE" \
        -addext "keyUsage=critical,digitalSignature" -addext "extendedKeyUsage=serverAuth" >"$2"
}

# SHA-256 of the certificate's public key, as agents pin it and the manager records the sink's
spki_sha256() { openssl x509 -noout -pubkey | openssl pkey -pubin -outform DER | sha256sum | cut -d' ' -f1; }

# Stops when certificate $2 has another key than the installed $1: agents with
# a key pin, and 0.8.0 agents, would refuse the manager. $3 not empty: allowed.
check_key_kept() {
    [ -s "$1" ] || return 0
    [ "$(spki_sha256 <"$1")" != "$(spki_sha256 <"$2")" ] || return 0
    [ -n "$3" ] || die "$2 has a new key; agents pinned to the current one, and 0.8.0 agents, would refuse this manager. Get a certificate for the current key (manager-operations.md section 2), or pass --replace-key"
    info "new manager key: set manager_spki_sha256 on every pinned or 0.8.0 agent to $(spki_sha256 <"$2")"
}

# PEM certificate served at $1:$2, or nothing
served_cert() { openssl s_client -connect "$1:$2" </dev/null 2>/dev/null | openssl x509 2>/dev/null || true; }

# TLS handshake with $1:$2 ($3 names it). The certificate must verify against
# the system store when $4 is not empty; otherwise a failure only prints the key.
# Sets TLS_VERIFIED (yes or empty) and TLS_KEY.
check_tls() {
    local host="$1" port="$2" what="$3" strict="$4" out leaf name=(-verify_hostname "$1")
    if is_ip "$host"; then name=(-verify_ip "$host"); fi
    out="$(openssl s_client -connect "$host:$port" "${name[@]}" \
        -verify_return_error -brief </dev/null 2>&1 || true)"
    leaf="$(served_cert "$host" "$port")"
    TLS_VERIFIED="" TLS_KEY=""
    if [ -n "$leaf" ]; then TLS_KEY="$(spki_sha256 <<<"$leaf")"; fi
    if grep -q 'Verification: OK' <<<"$out"; then
        TLS_VERIFIED=yes
        info "$what $host:$port: TLS OK, certificate verified for $host"
        return 0
    fi
    if [ -n "$strict" ] || [ -z "$leaf" ]; then
        printf '%s\n' "$out" | sed -n '1,5p' >&2
        die "$what at $host:$port: no verified TLS connection (wrong address, port blocked, or not signed by the CA given?)"
    fi
    info "$what $host:$port: TLS OK; it is trusted by its key, not by a CA"
    info "$what key: $TLS_KEY"
}

# Stops when an installed manager would refuse the sink just checked at $2
# (host:port), by the rules of TS §5.3. $1 is the audit queue folder.
check_sink_trust() {
    local file="$1/sink-trust" at="" value=""
    if [ -s "$file" ]; then
        read -r at value <"$file" || true
        [ "$at" = "${2,,}" ] || return 0
    elif [ ! -e "$file" ] && [ -e "$1/acked.json" ]; then
        value=system-ca
    fi
    case "$value" in
        "") return 0 ;;
        system-ca) [ -z "$TLS_VERIFIED" ] || return 0 ;;
        *) [ "$value" != "$TLS_KEY" ] || return 0 ;;
    esac
    die "this manager trusts another key or certificate for the audit sink $2 and would send it nothing. If the change is intended, run: sudo install -o bitscan-manager -g bitscan-manager -m 0600 /dev/null $file"
}

# Releases before 0.8.0 accept only certificates that verify against a CA
before_0_8() { dpkg --compare-versions "$1" lt '0.8.0~'; }

install_ca() {
    # $1 PEM file, $2 name in /usr/local/share/ca-certificates
    need_file "$1" "CA certificate"
    openssl x509 -in "$1" -noout >/dev/null 2>&1 || die "$1 is not a PEM certificate"
    install -o root -g root -m 0644 "$1" "/usr/local/share/ca-certificates/$2.crt"
    update-ca-certificates >/dev/null
    info "added $1 to the system CA store as $2"
}

# ---------------------------------------------------------------------------
# 1. ca: lab CA and server certificates (admin workstation, never a Bitscan host)
# ---------------------------------------------------------------------------
mode_ca() {
    local dir="." names=()
    while [ $# -gt 0 ]; do
        case "$1" in
            --dir) dir="$2"; shift 2 ;;
            -h|--help)
                cat <<EOF
Usage: $PROG ca [--dir DIR] NAME...
Creates DIR/manager-ca.pem and manager-ca.key (once), then a key and a
certificate (NAME.key, NAME.crt) for each DNS name or IP address, for example:
    $PROG ca --dir lab mgr.example sink.example
Keep manager-ca.key off every Bitscan host.
EOF
                return ;;
            -*) die "ca: unknown option $1" ;;
            *) names+=("$1"); shift ;;
        esac
    done
    [ "${#names[@]}" -gt 0 ] || die "ca: name at least one DNS name or IP address"
    need_cmd openssl
    mkdir -p "$dir"
    cd "$dir"
    if [ ! -s manager-ca.pem ]; then
        step "Creating the lab CA in $dir"
        openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc \
            -keyout manager-ca.key -out manager-ca.pem -days 1825 -subj "/CN=Bitscan lab CA" \
            -addext "keyUsage=critical,keyCertSign,cRLSign" 2>/dev/null
    fi
    local n san
    for n in "${names[@]}"; do
        step "Issuing a server certificate for $n"
        openssl req -new -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -noenc \
            -keyout "$n.key" -out "$n.csr" -subj "/CN=$n" 2>/dev/null
        san="DNS:$n"
        if is_ip "$n"; then san="IP:$n"; fi
        printf 'subjectAltName=%s\nbasicConstraints=critical,CA:FALSE\nkeyUsage=critical,digitalSignature\nextendedKeyUsage=serverAuth\n' \
            "$san" >"$n.ext"
        openssl x509 -req -in "$n.csr" -CA manager-ca.pem -CAkey manager-ca.key -CAcreateserial \
            -days 397 -extfile "$n.ext" -out "$n.crt" 2>/dev/null
        rm -f "$n.csr" "$n.ext"
        openssl verify -CAfile manager-ca.pem "$n.crt"
    done
    info "copy each NAME.crt, NAME.key and manager-ca.pem to its host, then delete the key copies here"
}

# ---------------------------------------------------------------------------
# 2. sink: rsyslog TLS receiver (runbook 1.2)
# ---------------------------------------------------------------------------
mode_sink() {
    local cert="" key="" ca="" allow="" name="" port=6514
    while [ $# -gt 0 ]; do
        case "$1" in
            --name) name="$2"; shift 2 ;;
            --cert) cert="$2"; shift 2 ;;
            --key) key="$2"; shift 2 ;;
            --ca) ca="$2"; shift 2 ;;
            --allow) allow="$2"; shift 2 ;;
            -h|--help)
                cat <<EOF
Usage: sudo $PROG sink --name ADDRESS [--allow MANAGER_ADDR]
           [--cert sink.crt --key sink.key --ca ca.pem]
Sets up rsyslog on this Ubuntu 24.04 host to accept the manager's audit entries
over TLS on TCP $port and write them to /var/log/bitscan-audit.log.
--name is the IP address or DNS name the manager uses for this host. Without
--cert it gets a self-signed certificate, kept on later runs; no CA is needed.
--allow adds a ufw rule for TCP $port from the manager's address only.
EOF
                return ;;
            *) die "sink: unknown option $1" ;;
        esac
    done
    need_root
    if [ -n "$cert$key$ca" ]; then
        need_file "$cert" "--cert"
        need_file "$key" "--key"
        need_file "$ca" "--ca"
        cmp -s <(openssl x509 -in "$cert" -noout -pubkey) <(openssl pkey -in "$key" -pubout) ||
            die "sink: $cert does not match $key"
    else
        [ -n "$name" ] || die "sink: --name is required without --cert"
    fi
    name="${name:-$(hostname -f 2>/dev/null || hostname)}"

    step "Installing rsyslog with TLS"
    DEBIAN_FRONTEND=noninteractive apt-get update -q >/dev/null
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q iproute2 openssl rsyslog rsyslog-gnutls >/dev/null

    step "Certificate files in /etc/rsyslog.d/tls"
    install -d -o root -g syslog -m 0750 /etc/rsyslog.d/tls
    [ -e /etc/rsyslog.d/tls/sink.key ] || install -o root -g syslog -m 0640 /dev/null /etc/rsyslog.d/tls/sink.key
    if [ -n "$cert" ]; then
        if [ -s /etc/rsyslog.d/tls/sink.crt ] &&
            [ "$(spki_sha256 </etc/rsyslog.d/tls/sink.crt)" != "$(spki_sha256 <"$cert")" ]; then
            info "WARNING: this changes the sink's key. A manager that recorded the old one sends nothing until its"
            info "/var/lib/bitscan/audit-queue/sink-trust is emptied and it is restarted (manager-install.md section 1.2)"
        fi
        install -o root -g syslog -m 0644 "$ca" /etc/rsyslog.d/tls/ca.pem
        install -o root -g syslog -m 0644 "$cert" /etc/rsyslog.d/tls/sink.crt
        cat "$key" >/etc/rsyslog.d/tls/sink.key
        info "delete your copy of $key"
    elif [ -s /etc/rsyslog.d/tls/sink.crt ]; then
        info "keeping the installed certificate"
    else
        install -o root -g syslog -m 0644 /dev/null /etc/rsyslog.d/tls/sink.crt
        make_self_signed "$name" /etc/rsyslog.d/tls/sink.crt /etc/rsyslog.d/tls/sink.key
        info "self-signed certificate for $name made, valid 10 years"
    fi
    # rsyslog wants a CA file even though it asks clients for no certificate
    [ -s /etc/rsyslog.d/tls/ca.pem ] ||
        install -o root -g syslog -m 0644 /etc/rsyslog.d/tls/sink.crt /etc/rsyslog.d/tls/ca.pem
    info "sink key: $(spki_sha256 </etc/rsyslog.d/tls/sink.crt)"

    step "Receiver configuration /etc/rsyslog.d/60-bitscan-audit.conf"
    install -o root -g root -m 0644 /dev/null /etc/rsyslog.d/60-bitscan-audit.conf
    cat >/etc/rsyslog.d/60-bitscan-audit.conf <<EOF
# Bitscan manager audit entries: TLS only on TCP $port, written to one file
global(
    DefaultNetstreamDriver="gtls"
    DefaultNetstreamDriverCAFile="/etc/rsyslog.d/tls/ca.pem"
    DefaultNetstreamDriverCertFile="/etc/rsyslog.d/tls/sink.crt"
    DefaultNetstreamDriverKeyFile="/etc/rsyslog.d/tls/sink.key"
    maxMessageSize="1m"
)
module(load="imtcp" StreamDriver.Name="gtls" StreamDriver.Mode="1" StreamDriver.AuthMode="anon" MaxFrameSize="1048576")
ruleset(name="bitscan-audit") {
    action(type="omfile" file="/var/log/bitscan-audit.log")
}
input(type="imtcp" port="$port" ruleset="bitscan-audit")
EOF
    rsyslogd -N1 >/dev/null 2>&1 || { rsyslogd -N1 || true; die "sink: rsyslog rejects the configuration"; }
    systemctl restart rsyslog
    sleep 1
    ss -ltn "sport = :$port" | grep -q LISTEN || die "sink: rsyslog does not listen on $port (check: dmesg | grep -i apparmor)"
    info "rsyslog listens on TCP $port"

    if [ -n "$allow" ]; then
        if command -v ufw >/dev/null && ufw status | grep -q 'Status: active'; then
            ufw allow from "$allow" to any port "$port" proto tcp >/dev/null
            info "ufw: TCP $port allowed from $allow"
        else
            info "ufw is not active; allow TCP $port only from $allow in your firewall"
        fi
    fi
    info "on the manager use --sink syslog+tls://$name:$port"
}

# ---------------------------------------------------------------------------
# 3. manager: everything on the manager host (runbook 2-11)
# ---------------------------------------------------------------------------
SECRETS=/etc/bitscan/secrets
ENV_FILE=/etc/bitscan/manager.env
HBA=/etc/postgresql/16/main/pg_hba.conf
HBA_MARK='# Bitscan roles: TLS only, from this host only, to the bitscan database only'

psql_su() { runuser -u postgres -- psql -X -q -v ON_ERROR_STOP=1 "$@"; }

# Gives a role a new random password: PostgreSQL gets only the SCRAM verifier,
# the password goes only into the role's DSN file. Skipped if the file is set.
set_role_password() {
    local role="$1" file="$2"
    if [ -s "$file" ]; then
        info "$file already set; keeping $role's password"
        return
    fi
    python3.12 -I - "$role" "$file.new" <<'PY' | psql_su -d bitscan
import base64, hashlib, hmac, secrets, sys
role, path = sys.argv[1], sys.argv[2]
password = secrets.token_urlsafe(32)
salt = secrets.token_bytes(16)
salted = hashlib.pbkdf2_hmac("sha256", password.encode(), salt, 4096)
client_key = hmac.new(salted, b"Client Key", "sha256").digest()
server_key = hmac.new(salted, b"Server Key", "sha256").digest()
b64 = lambda raw: base64.b64encode(raw).decode()
verifier = f"SCRAM-SHA-256$4096:{b64(salt)}${b64(hashlib.sha256(client_key).digest())}:{b64(server_key)}"
with open(path, "w") as handle:
    handle.write(
        f"host=127.0.0.1 port=5432 dbname=bitscan user={role} password={password} sslmode=require\n"
    )
print(f"ALTER ROLE {role} PASSWORD '{verifier}';")
PY
    # Copy onto the existing 0600 file, so its owner and mode stay.
    cat "$file.new" >"$file"
    rm -f "$file.new"
    info "$role: new password set, written to $file"
}

# The manager's data key: 32 random bytes, base64, one line (TS §8.6). An
# existing key is never replaced: that would orphan every stored TOTP seed and
# kubeconfig.
make_data_key() {
    local file="$1"
    if [ -s "$file" ]; then
        [ "$(head -n 1 "$file" | base64 -d 2>/dev/null | wc -c)" -eq 32 ] ||
            die "$file already holds something that is not a base64 32-byte key; not overwriting"
        info "$file already set; keeping the data key"
        return
    fi
    head -c 32 /dev/urandom | base64 >"$file"
    chmod 0600 "$file"
    info "data key written to $file; back it up offline, apart from database backups: if it is lost, every TOTP seed and kubeconfig is lost"
}

mode_manager() {
    local name="" cert="" key="" ca="" replace_key=""
    local sink="" sink_ca="" release="" listen="" admin=""
    while [ $# -gt 0 ]; do
        case "$1" in
            --name) name="$2"; shift 2 ;;
            --cert) cert="$2"; shift 2 ;;
            --key) key="$2"; shift 2 ;;
            --ca) ca="$2"; shift 2 ;;
            --sink) sink="$2"; shift 2 ;;
            --sink-ca) sink_ca="$2"; shift 2 ;;
            --replace-key) replace_key=yes; shift ;;
            --release-dir) release="$2"; shift 2 ;;
            --listen) listen="$2"; shift 2 ;;
            --admin) admin="$2"; shift 2 ;;
            -h|--help)
                cat <<EOF
Usage: sudo $PROG manager --name ADDRESS [--cert manager.crt --key manager.key [--ca manager-ca.pem]]
           --sink syslog+tls://sink.example:6514 | https://audit.example/bitscan [--sink-ca CA.pem]
           --release-dir DIR [--listen 0.0.0.0:8443] [--admin NAME]

Order: the audit sink is checked first (TLS), then PostgreSQL, user and
folders, configuration and secrets (including the data key), the software, the
units, the schema, the manager and the first admin. Safe to run again: secrets
that are already set, including the data key, are kept.

--name is the IP address or DNS name agents and browsers use. Without --cert and
--key the manager gets a self-signed certificate for it (kept on later runs):
agents need no CA file, and browsers show a warning until they trust it.
Replacing the certificate later needs one for the same key, or --replace-key.
--release-dir holds the wheel, the requirements file, the four unit files and
SHA256SUMS, copied by hand from the release page (never fetched from the
download host). --ca is the CA that signed the manager's certificate, for the
readyz check; leave it out for a public CA. The sink needs no CA: the manager
records its key on the first connection. --sink-ca adds a private CA to the
system CA store and verifies the sink against it instead.
EOF
                return ;;
            *) die "manager: unknown option $1" ;;
        esac
    done
    need_root
    [ -n "$name" ] || die "manager: --name is required"
    [ -n "$sink" ] || die "manager: --sink is required"
    [ -n "$release" ] || die "manager: --release-dir is required"
    case "$sink" in syslog+tls://*|https://*) ;; *) die "manager: --sink must be syslog+tls:// or https://" ;; esac
    local port="${listen##*:}"
    port="${port:-8443}"

    step "Host checks"
    # shellcheck source=/dev/null
    . /etc/os-release
    [ "${ID:-}" = ubuntu ] && [ "${VERSION_ID:-}" = 24.04 ] || die "the manager host must be Ubuntu 24.04"
    [ "$(dpkg --print-architecture)" = amd64 ] || die "the manager host must be amd64"
    timedatectl set-ntp true >/dev/null 2>&1 || info "timedatectl set-ntp failed; install systemd-timesyncd"
    timedatectl show -p NTPSynchronized --value | grep -qx yes ||
        die "clock not NTP-synced yet; wait a minute and run again"
    info "Ubuntu 24.04 amd64, clock synchronised"

    step "TLS tools"
    DEBIAN_FRONTEND=noninteractive apt-get update -q >/dev/null
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q curl ca-certificates openssl >/dev/null

    # --- Audit sink first: nothing else is installed until it answers over TLS ---
    step "Audit sink (checked first)"
    if [ -n "$sink_ca" ]; then install_ca "$sink_ca" bitscan-audit-sink-ca; fi
    local sh sp
    case "$sink" in
        syslog+tls://*) read -r sh sp < <(url_host_port "$sink" 6514) ;;
        *) read -r sh sp < <(url_host_port "$sink" 443) ;;
    esac
    check_tls "$sh" "$sp" "audit sink" "$sink_ca"
    local sink_verified="$TLS_VERIFIED"
    check_sink_trust /var/lib/bitscan/audit-queue "$sh:$sp"

    step "Packages"
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q \
        postgresql-16 postgresql-16-debversion python3.12 python3.12-venv >/dev/null
    info "PostgreSQL 16, debversion and Python 3.12 installed"

    step "Release files"
    local f wheel reqs version
    [ -d "$release" ] || die "--release-dir $release is not a folder; download the release files into it first"
    wheel="$(find "$release" -maxdepth 1 -name 'bitscan_manager-*-py3-none-any.whl' -printf '%f\n' | sort | tail -n 1)"
    [ -n "$wheel" ] || die "no bitscan_manager-*.whl in $release"
    version="${wheel#bitscan_manager-}"
    version="${version%%-py3*}"
    reqs="bitscan-manager-$version-requirements.txt"
    local units=(bitscan-manager.service bitscan-manager-migrate.service bitscan-manager-maintain.service bitscan-manager-maintain.timer)
    need_file "$release/SHA256SUMS" "SHA256SUMS copied from the release page"
    for f in "$wheel" "$reqs" "${units[@]}"; do
        need_file "$release/$f" "release file"
        (cd "$release" && grep -E "^[0-9a-f]{64}  \*?$f\$" SHA256SUMS | sha256sum -c --quiet -) ||
            die "$f: checksum missing from SHA256SUMS or FAILED"
    done
    info "release $version: all six files match SHA256SUMS"
    if [ -z "$sink_verified" ] && before_0_8 "$version"; then
        die "manager $version accepts only an audit sink whose certificate verifies; use release 0.8.0 or later, or pass --sink-ca"
    fi

    step "Manager certificate"
    local check=-checkhost
    if is_ip "$name"; then check=-checkip; fi
    if [ -n "$ca" ] && [ -z "$cert" ] && [ ! -s "$SECRETS/tls.crt" ]; then
        die "manager: --ca needs --cert and --key; leave all three out for a self-signed certificate"
    fi
    if [ -n "$cert$key" ]; then
        need_file "$cert" "--cert"
        need_file "$key" "--key"
        cmp -s <(openssl x509 -in "$cert" -noout -pubkey) <(openssl pkey -in "$key" -pubout) ||
            die "$cert does not match $key"
        openssl x509 -in "$cert" -noout "$check" "$name" | grep -q 'does match' ||
            die "$cert is not valid for $name"
        if [ -n "$ca" ]; then
            openssl verify -CAfile "$ca" -untrusted "$cert" "$cert" >/dev/null || die "$cert does not verify against $ca"
        else
            openssl verify -untrusted "$cert" "$cert" >/dev/null || die "$cert does not verify against the system CA store (pass --ca)"
        fi
        info "$cert: matches its key, valid for $name, chain verifies"
        check_key_kept "$SECRETS/tls.crt" "$cert" "$replace_key"
    elif [ -s "$SECRETS/tls.crt" ]; then
        openssl x509 -in "$SECRETS/tls.crt" -noout "$check" "$name" | grep -q 'does match' ||
            die "the installed certificate is not valid for $name; pass --cert and --key, or empty $SECRETS/tls.crt to make a new one with the same key"
        info "keeping the installed certificate"
    else
        info "none given: a self-signed certificate for $name is made below"
    fi

    step "PostgreSQL 16 cluster"
    local cluster pg_port pg_state i
    cluster="$(pg_lsclusters -h | awk '$1 == "16" && $2 == "main" {print $3, $4}')"
    [ -n "$cluster" ] ||
        die "no PostgreSQL 16 cluster 'main' (pg_lsclusters); create it with: pg_createcluster 16 main --start"
    read -r pg_port pg_state <<<"$cluster"
    [ "$pg_port" = 5432 ] ||
        die "cluster 16/main uses port $pg_port, not 5432; see what holds 5432: ss -ltnp 'sport = :5432'"
    if [ "$pg_state" != online ]; then
        systemctl enable --now postgresql@16-main >/dev/null 2>&1 ||
            die "cluster 16/main does not start; see journalctl -u postgresql@16-main"
    fi
    for i in $(seq 1 30); do
        pg_isready -q -p 5432 && break
        sleep 1
    done
    pg_isready -q -p 5432 || die "PostgreSQL 16 does not answer on 5432; see journalctl -u postgresql@16-main"
    info "cluster 16/main online on port 5432"

    step "PostgreSQL roles and database"
    [ "$(psql_su -Atc 'SHOW ssl')" = on ] || die "PostgreSQL has TLS off"
    if [ "$(psql_su -Atc "SELECT 1 FROM pg_database WHERE datname = 'bitscan'")" = 1 ]; then
        info "database bitscan exists; bootstrap skipped"
    else
        psql_su <<'SQL'
CREATE ROLE bitscan_owner NOLOGIN;
CREATE ROLE bitscan_app LOGIN;
CREATE ROLE bitscan_retention LOGIN;
CREATE ROLE bitscan_migrate LOGIN IN ROLE bitscan_owner;
CREATE DATABASE bitscan OWNER bitscan_owner;
REVOKE ALL ON DATABASE bitscan FROM PUBLIC;
GRANT CONNECT ON DATABASE bitscan TO bitscan_app, bitscan_retention, bitscan_migrate;
\c bitscan
ALTER SCHEMA public OWNER TO bitscan_owner;
GRANT USAGE ON SCHEMA public TO bitscan_app, bitscan_retention;
-- Extensions need a superuser; the CREATE EXTENSION lines in the DDL are then no-ops
CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS debversion;
SQL
        info "roles, database and extensions created"
    fi

    step "pg_hba.conf: TLS only, from this host only"
    if grep -qxF "$HBA_MARK" "$HBA"; then
        info "Bitscan lines already present"
    else
        local tmp
        tmp="$(mktemp)"
        {
            printf '%s\n' "$HBA_MARK"
            printf '%s\n' 'local      all      bitscan_app,bitscan_retention,bitscan_migrate                 reject'
            printf '%s\n' 'hostnossl  all      bitscan_app,bitscan_retention,bitscan_migrate  all            reject'
            printf '%s\n' 'hostssl    bitscan  bitscan_app,bitscan_retention,bitscan_migrate  127.0.0.1/32   scram-sha-256'
            printf '%s\n' 'host       all      bitscan_app,bitscan_retention,bitscan_migrate  all            reject'
            cat "$HBA"
        } >"$tmp"
        cat "$tmp" >"$HBA"
        rm -f "$tmp"
    fi
    systemctl reload postgresql
    [ -z "$(psql_su -Atc 'SELECT line_number, error FROM pg_hba_file_rules WHERE error IS NOT NULL')" ] ||
        die "pg_hba.conf has errors"
    local role out
    for role in bitscan_app bitscan_retention bitscan_migrate; do
        out="$(psql -X -w "host=127.0.0.1 dbname=bitscan user=$role sslmode=disable" -c '' 2>&1 || true)"
        grep -q 'no encryption' <<<"$out" || die "$role: a connection without TLS was not refused"
    done
    info "connections without TLS are refused for all three roles"

    step "User and folders"
    id bitscan-manager >/dev/null 2>&1 ||
        adduser --system --group --no-create-home --home /nonexistent --shell /usr/sbin/nologin bitscan-manager >/dev/null
    install -d -o root -g root -m 0755 /var/lib/bitscan
    install -d -o root -g bitscan-manager -m 0750 /var/lib/bitscan/bits
    install -d -o bitscan-manager -g bitscan-manager -m 0750 /var/lib/bitscan/bits/uploaded
    install -d -o bitscan-manager -g bitscan-manager -m 0700 /var/lib/bitscan/audit-queue

    step "Configuration and secrets"
    install -d -o root -g root -m 0755 /etc/bitscan
    install -d -o root -g root -m 0700 "$SECRETS"
    [ -e "$ENV_FILE" ] || install -o root -g root -m 0600 /dev/null "$ENV_FILE"
    for f in app.dsn retention.dsn migrate.dsn tls.crt tls.key; do
        [ -e "$SECRETS/$f" ] || install -o root -g root -m 0600 /dev/null "$SECRETS/$f"
    done
    {
        printf 'BITSCAN_AUDIT_SINK=%s\n' "$sink"
        if [ -n "$listen" ]; then printf 'BITSCAN_LISTEN=%s\n' "$listen"; fi
    } >"$ENV_FILE"
    info "$ENV_FILE written"
    set_role_password bitscan_app "$SECRETS/app.dsn"
    set_role_password bitscan_retention "$SECRETS/retention.dsn"
    set_role_password bitscan_migrate "$SECRETS/migrate.dsn"
    if [ -n "$cert" ]; then
        cat "$cert" >"$SECRETS/tls.crt"
        cat "$key" >"$SECRETS/tls.key"
        info "certificate and key copied; delete your working copy of $key"
    elif [ ! -s "$SECRETS/tls.crt" ]; then
        make_self_signed "$name" "$SECRETS/tls.crt" "$SECRETS/tls.key"
        info "self-signed certificate for $name made, valid 10 years"
    fi
    make_data_key "$SECRETS/data.key"

    step "Software $version"
    [ -x /opt/bitscan-manager/bin/pip ] || (umask 022 && python3.12 -m venv /opt/bitscan-manager)
    (umask 022 && /opt/bitscan-manager/bin/pip install -q --require-hashes --only-binary :all: -r "$release/$reqs")
    (umask 022 && /opt/bitscan-manager/bin/pip install -q --no-deps --no-index "$release/$wheel")
    ln -sfn /opt/bitscan-manager/bin/bitscan-manager /usr/bin/bitscan-manager
    [ -z "$(find /opt/bitscan-manager ! -type l -perm /022)" ] || die "files in /opt/bitscan-manager are group- or world-writable"
    info "installed in /opt/bitscan-manager"

    step "Units (as released, never edited)"
    for f in "${units[@]}"; do
        install -o root -g root -m 0644 "$release/$f" /etc/systemd/system/
    done
    systemctl daemon-reload
    out="$(cd /etc/systemd/system && systemd-analyze verify "${units[@]}" 2>&1 || true)"
    [ -z "$out" ] || { printf '%s\n' "$out" >&2; die "systemd-analyze verify reported problems"; }

    step "Database schema and maintenance"
    systemctl start bitscan-manager-migrate
    systemctl start bitscan-manager-maintain.service
    systemctl enable --now bitscan-manager-maintain.timer >/dev/null 2>&1
    info "migrated; maintenance ran and runs daily"

    step "Start the manager"
    systemctl enable bitscan-manager >/dev/null 2>&1
    systemctl restart bitscan-manager
    # Trust exactly the installed certificate; its chain was checked above
    local cacert=(--cacert "$SECRETS/tls.crt") ready="" i addr="${listen%:*}"
    case "$addr" in ""|0.0.0.0|"$listen") addr=127.0.0.1 ;; esac
    for i in $(seq 1 15); do
        ready="$(curl -sS "${cacert[@]}" --connect-to "$name:$port:$addr:$port" "https://$name:$port/readyz" 2>/dev/null || true)"
        [ "$ready" = '{"status":"ok"}' ] && break
        sleep 1
    done
    [ "$ready" = '{"status":"ok"}' ] ||
        die "readyz answered '${ready:-nothing}' after $i tries; see journalctl -u bitscan-manager"
    info "https://$name:$port/readyz: ok"

    step "Install checks"
    local pid caps
    pid="$(systemctl show -p MainPID --value bitscan-manager)"
    [ "$(systemctl show -p User --value bitscan-manager)" = bitscan-manager ] || die "the service does not run as bitscan-manager"
    caps="$(grep -E '^(CapEff|CapPrm|CapBnd|CapAmb):' "/proc/$pid/status" | awk '{print $2}' | sort -u)"
    [ "$caps" = 0000000000000000 ] || die "the manager has capabilities"
    grep -qE '^NoNewPrivs:\s+1' "/proc/$pid/status" || die "NoNewPrivs is not set"
    if runuser -u bitscan-manager -- cat "$SECRETS/migrate.dsn" >/dev/null 2>&1; then
        die "bitscan-manager can read migrate.dsn"
    fi
    info "runs as bitscan-manager, no capabilities, NoNewPrivs, secrets unreadable to it"

    if [ -n "$admin" ]; then
        step "First admin $admin"
        bitscan-manager users create-admin "$admin"
    fi

    step "Done"
    info "sign in at https://$name:$port/ and enrol TOTP (admins must)"
    info "then check the sink: the sign-in writes auth.login, the enrolment auth.totp_enrol"
    case "$sink" in
        syslog+tls://*) info "on the sink host: sudo grep -c '\"action\":\"auth.login\"' /var/log/bitscan-audit.log" ;;
    esac
    info "manager key (for the optional --pin on agents): $(spki_sha256 <"$SECRETS/tls.crt")"
    info "on each agent host: sudo $PROG agent --host $name --port $port --release-dir DIR"
}

# ---------------------------------------------------------------------------
# 4. agent: install and enrol bitscan-agent on this host (agent-install.md)
# ---------------------------------------------------------------------------
AGENT_CA=/etc/bitscan/ca.pem
AGENT_YAML=/etc/bitscan/agent.yaml
INSTALL_ENV=/etc/bitscan/install.env

# The agent package is installed and configured, and has its agent.yaml
pkg_installed() {
    [ -e "$AGENT_YAML" ] && dpkg-query -W -f='${Status}' bitscan-agent 2>/dev/null | grep -q 'ok installed'
}

# Stops when the installed agent.yaml has another value than $2 for key $1
check_agent_yaml() {
    local have
    have="$(sed -n "s/^$1:[[:space:]]*//p" "$AGENT_YAML" | tr -d "'\"" | sed 's/[[:space:]]*#.*//; s/[[:space:]]*$//')"
    [ "$have" = "$2" ] ||
        die "this host already has an $AGENT_YAML, with $1 '$have', not '$2'. Edit it (sudoedit $AGENT_YAML), restart bitscan-agent if it is installed, then run this again if the host still needs a new token"
}

mode_agent() {
    local url="" mhost="" mport="" manager_ip="" ca="" pin="" release="" token_file=""
    while [ $# -gt 0 ]; do
        case "$1" in
            --host) mhost="$2"; shift 2 ;;
            --port) mport="$2"; shift 2 ;;
            --manager-url) url="$2"; shift 2 ;;
            --manager-ip) manager_ip="$2"; shift 2 ;;
            --ca) ca="$2"; shift 2 ;;
            --pin) pin="$2"; shift 2 ;;
            --release-dir) release="$2"; shift 2 ;;
            --token-file) token_file="$2"; shift 2 ;;
            -h|--help)
                cat <<EOF
Usage: sudo $PROG agent --host ADDRESS [--port 8443] --release-dir DIR
           [--pin 64-HEX] [--ca manager-ca.pem] [--manager-ip ADDR] [--token-file FILE]

--host is the manager's IP address or name; no certificate or CA file is
needed. The agent accepts any manager certificate and stores none, so whoever
can intercept the connection can pose as the manager. --pin accepts only that
manager key. --ca verifies the manager by its CA.

Checks the host, makes sure the manager's name resolves (--manager-ip adds an
/etc/hosts line when it does not), installs the CA, if given, as $AGENT_CA,
checks the manager over TLS (and the pin, if given), verifies the .deb against SHA256SUMS,
then installs it through a root-only $INSTALL_ENV, which the package deletes.

The bse_ enrolment token is asked at a hidden prompt, or read from the first
line of --token-file (delete that file afterwards). Create the token in the
manager under Enrolment tokens. On a host where the agent is already installed,
the same command re-enrols it with the new token.

--manager-url https://NAME[:PORT] can replace --host and --port; without a port
it uses 443. --release-dir holds
bitscan-agent_<version>_amd64.deb and SHA256SUMS copied from the release page.
EOF
                return ;;
            *) die "agent: unknown option $1" ;;
        esac
    done
    need_root
    if [ -n "$mhost" ]; then
        [ -z "$url" ] || die "agent: give --host or --manager-url, not both"
        [[ "$mhost" =~ ^[A-Za-z0-9][A-Za-z0-9.-]*$ ]] || die "agent: --host must be an IPv4 address or a host name"
        mport="${mport:-8443}"
        { [[ "$mport" =~ ^[0-9]{1,5}$ ]] && [ "$((10#$mport))" -ge 1 ] && [ "$((10#$mport))" -le 65535 ]; } ||
            die "agent: --port must be 1 to 65535"
        url="https://$mhost:$mport"
    elif [ -n "$mport" ]; then
        die "agent: --port needs --host"
    fi
    [ -n "$url" ] || die "agent: --host is required"
    [ -n "$release" ] || die "agent: --release-dir is required"
    case "$url" in
        https://*) ;;
        *) die "agent: --manager-url must be https:// (the agent refuses plain HTTP)" ;;
    esac
    url="${url%/}"
    if [ -n "$pin" ] && ! [[ "$pin" =~ ^[0-9a-f]{64}$ ]]; then
        die "agent: --pin must be 64 lowercase hexadecimal characters"
    fi
    local host port
    read -r host port < <(url_host_port "$url" 443)

    step "Host checks"
    # shellcheck source=/dev/null
    . /etc/os-release
    case "${ID:-}:${VERSION_ID:-}" in
        ubuntu:22.04|ubuntu:24.04) ;;
        *) die "agent hosts must be Ubuntu 22.04 or 24.04" ;;
    esac
    [ "$(dpkg --print-architecture)" = amd64 ] || die "agent hosts must be amd64"
    [ "$(stat -fc %T /sys/fs/cgroup)" = cgroup2fs ] || die "the host must use the unified cgroup v2 hierarchy"
    timedatectl set-ntp true >/dev/null 2>&1 || info "timedatectl set-ntp failed; install systemd-timesyncd"
    timedatectl show -p NTPSynchronized --value | grep -qx yes ||
        die "clock not NTP-synced yet; wait a minute and run again"
    info "Ubuntu $VERSION_ID amd64, cgroup v2, clock synchronised"
    info "machine id $(cut -c1-8 /etc/machine-id)…: if this host is a clone, regenerate it first (agent-install.md section 1)"

    step "Tools"
    DEBIAN_FRONTEND=noninteractive apt-get update -q >/dev/null
    DEBIAN_FRONTEND=noninteractive apt-get install -y -q curl ca-certificates openssl >/dev/null

    step "Manager name $host"
    local resolved
    resolved="$(resolve_v4 "$host")"
    if [ -z "$resolved" ]; then
        [ -n "$manager_ip" ] || die "$host does not resolve; pass --manager-ip or add it to DNS"
        printf '%s %s\n' "$manager_ip" "$host" >>/etc/hosts
        resolved="$manager_ip"
        info "added '$manager_ip $host' to /etc/hosts"
    elif [ -n "$manager_ip" ] && [ "$resolved" != "$manager_ip" ]; then
        die "$host resolves to $resolved, not $manager_ip; fix this line: $(grep -n -w "$host" /etc/hosts || echo 'none in /etc/hosts, check DNS')"
    fi
    info "$host resolves to $resolved"

    step "Manager TLS"
    local cafile=()
    if [ -n "$ca" ]; then
        need_file "$ca" "--ca"
        openssl x509 -in "$ca" -noout >/dev/null 2>&1 || die "$ca is not a PEM certificate"
        # Under /etc, readable by all: the agent unit hides /home, /root and /tmp
        install -d -o root -g root -m 0755 /etc/bitscan
        install -o root -g root -m 0644 "$ca" "$AGENT_CA"
        cafile=(-CAfile "$AGENT_CA")
        info "CA installed as $AGENT_CA"
    fi
    local ready curl_ca=(-k)
    if [ -n "$ca" ]; then
        local out verify=(-verify_hostname "$host")
        if is_ip "$host"; then verify=(-verify_ip "$host"); fi
        out="$(openssl s_client -connect "$host:$port" "${verify[@]}" \
            -verify_return_error -brief "${cafile[@]}" </dev/null 2>&1 || true)"
        if ! grep -q 'Verification: OK' <<<"$out"; then
            printf '%s\n' "$out" | sed -n '1,5p' >&2
            die "manager at $host:$port: TLS verification failed (wrong --ca? port $port blocked?)"
        fi
        info "manager $host:$port: TLS OK, certificate verified"
        curl_ca=(--cacert "$AGENT_CA")
    fi
    local leaf served name=(-verify_hostname "$host")
    if is_ip "$host"; then name=(-verify_ip "$host"); fi
    TLS_VERIFIED=""
    if openssl s_client -connect "$host:$port" "${name[@]}" -verify_return_error -brief </dev/null 2>&1 |
        grep 'Verification: OK' >/dev/null; then TLS_VERIFIED=yes; fi
    leaf="$(served_cert "$host" "$port")"
    [ -n "$leaf" ] || die "manager at $host:$port: no TLS answer (wrong address? port $port blocked?)"
    served="$(spki_sha256 <<<"$leaf")"
    if [ -n "$pin" ]; then
        [ "$served" = "$pin" ] || die "the manager's key does not match --pin; recompute the pin on the manager host"
        info "manager key matches the pin"
    elif [ -z "$ca" ]; then
        info "manager key: $served"
        info "the agent does not check it; pass --pin or --ca to have it checked on every connection"
    fi
    ready="$(curl -sS "${curl_ca[@]}" "$url/readyz" 2>&1 || true)"
    [ "$ready" = '{"status":"ok"}' ] || die "manager readyz answered '$ready'"
    info "$url/readyz: ok"

    step "Package"
    [ -d "$release" ] || die "--release-dir $release is not a folder"
    local deb
    deb="$(find "$release" -maxdepth 1 -name 'bitscan-agent_*_amd64.deb' -printf '%f\n' | sort -V | tail -n 1)"
    [ -n "$deb" ] || die "no bitscan-agent_*_amd64.deb in $release"
    need_file "$release/SHA256SUMS" "SHA256SUMS copied from the release page"
    (cd "$release" && grep -E "^[0-9a-f]{64}  \*?$deb\$" SHA256SUMS | sha256sum -c --quiet -) ||
        die "$deb: checksum missing from SHA256SUMS or FAILED"
    info "$deb matches SHA256SUMS"
    local installed="" deb_version
    deb_version="$(dpkg-deb -f "$release/$deb" Version)"
    if pkg_installed; then
        installed="$(dpkg-query -W -f='${Status} ${Version}' bitscan-agent 2>/dev/null | sed -n 's/^.* ok installed //p')"
    fi
    if [ -z "$ca" ] && before_0_8 "${installed:-$deb_version}" && [ -z "$TLS_VERIFIED" ]; then
        die "agent ${installed:-$deb_version} needs the manager's CA; use release 0.8.0 or later (on an installed host upgrade it first, agent-install.md section 6), or pass --ca"
    fi
    if [ -e "$AGENT_YAML" ]; then
        # An agent.yaml, also one that apt remove left, is kept: the package
        # then takes only a new token
        check_agent_yaml manager_url "$url"
        if [ -n "$ca" ]; then check_agent_yaml ca_file "$AGENT_CA"; fi
        if [ -n "$pin" ]; then check_agent_yaml manager_spki_sha256 "$pin"; fi
        [ -z "$installed" ] || [ "$installed" = "$deb_version" ] ||
            info "note: agent $installed stays installed; upgrade it to $deb_version with agent-install.md section 6"
    fi

    step "Enrolment token"
    local token=""
    if [ -n "$token_file" ]; then
        need_file "$token_file" "--token-file"
        token="$(sed -n '1p' "$token_file")"
    else
        [ -t 0 ] || die "no terminal for the token prompt; use --token-file"
        read -rs -p "    bse_ enrolment token (hidden): " token
        echo
    fi
    token="${token//[[:space:]]/}"
    case "$token" in
        bse_?*) ;;
        *) die "the enrolment token must start with bse_" ;;
    esac

    # /etc/bitscan must be root-owned and not group/other-writable, and
    # install.env a 0600 root:root file, or the package refuses it.
    install -d -o root -g root -m 0755 /etc/bitscan
    chmod go-w /etc/bitscan
    rm -f "$INSTALL_ENV"
    install -o root -g root -m 0600 /dev/null "$INSTALL_ENV"
    local reenrol=no
    if pkg_installed; then reenrol=yes; fi
    if [ -e "$AGENT_YAML" ]; then
        # The package then accepts only the new token
        printf 'ENROL_TOKEN=%s\n' "$token" >"$INSTALL_ENV"
    else
        {
            printf 'MANAGER_URL=%s\n' "$url"
            printf 'ENROL_TOKEN=%s\n' "$token"
            if [ -n "$ca" ]; then printf 'CA_FILE=%s\n' "$AGENT_CA"; fi
            if [ -n "$pin" ]; then printf 'MANAGER_SPKI_SHA256=%s\n' "$pin"; fi
        } >"$INSTALL_ENV"
    fi
    token=""
    if [ -n "$token_file" ]; then info "token read; delete $token_file"; fi

    if [ "$reenrol" = yes ]; then
        step "Re-enrolling the installed agent"
        DEBIAN_FRONTEND=noninteractive dpkg-reconfigure bitscan-agent ||
            die "re-enrolment failed; the line starting 'bitscan-agent:' above names the cause"
    else
        step "Installing $deb"
        local deb_path
        deb_path="$(cd "$release" && pwd)/$deb"
        DEBIAN_FRONTEND=noninteractive apt-get install -y -q "$deb_path" ||
            die "install stopped; fix the cause named in the 'bitscan-agent:' line, then: dpkg --configure bitscan-agent"
    fi
    [ ! -e "$INSTALL_ENV" ] || die "$INSTALL_ENV is still there; the package did not take it"

    step "Services"
    systemctl is-enabled -q bitscan-agent.service bitscan-runner.socket || die "the agent units are not enabled"
    systemctl is-active -q bitscan-agent.service bitscan-runner.socket || die "the agent units are not active; see journalctl -u bitscan-agent"
    local i
    for i in $(seq 1 20); do
        [ -s /var/lib/bitscan-agent/agent_id ] && break
        sleep 1
    done
    if [ -s /var/lib/bitscan-agent/agent_id ]; then
        info "enrolment request sent; agent id $(cat /var/lib/bitscan-agent/agent_id)"
    else
        info "no enrolment answer yet; see journalctl -u bitscan-agent -n 20"
    fi
    journalctl -u bitscan-agent -n 5 --no-pager -o cat | sed 's/^/    | /'

    step "Done"
    info "approve this host in the manager under Enrolment requests (unless the token has auto_approve)"
    info "after approval the first inventory arrives with the first inventory job"
}

MODE="${1:-}"
[ $# -gt 0 ] && shift
case "$MODE" in
    ca) mode_ca "$@" ;;
    sink) mode_sink "$@" ;;
    manager) mode_manager "$@" ;;
    agent) mode_agent "$@" ;;
    *)
        sed -n '2,21p' "$0" | sed 's/^# \{0,1\}//'
        exit 2 ;;
esac
