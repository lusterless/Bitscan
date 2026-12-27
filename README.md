# Bitscan

**Know what is installed on every Ubuntu host, and whether it meets your standard.**

Bitscan inventories your Ubuntu endpoints and runs compliance checks written in XML `.bit` policy files. A manager holds the data and the policies. Agents on the hosts do the work. **Agents only pull: the manager never connects to a host and never pushes a command.**

| | |
|---|---|
| **Current release** | manager `0.8.2`, agent package `0.8.2-1` |
| **Manager host** | Ubuntu 24.04, amd64 |
| **Agent hosts** | Ubuntu 22.04 or 24.04, amd64, cgroup v2 |

```mermaid
flowchart LR
    subgraph H["Your hosts (Ubuntu 22.04 / 24.04)"]
        A1["bitscan-agent<br/>+ bitscan-runner"]
        A2["bitscan-agent<br/>+ bitscan-runner"]
    end
    subgraph M["Manager (Ubuntu 24.04)"]
        API["HTTPS API + web UI<br/>:8443"]
        DB[("PostgreSQL 16")]
        API --- DB
    end
    S["Audit sink<br/>syslog+tls or HTTPS"]
    A1 -- "heartbeat · pull jobs · upload results" --> API
    A2 -- "heartbeat · pull jobs · upload results" --> API
    API -- "every audit entry" --> S
```

## What you get

| | Capability | In short |
|---|---|---|
| 📦 | **Inventory** | Every host reports its OS and full `dpkg` package list. This is mandatory and cannot be turned off. |
| 🔍 | **Package search** | Find a package by name, version, architecture or host, across the whole fleet. Export to CSV. |
| ✅ | **Compliance scans** | One `<Policy>` in a `.bit` file is one compliance profile. Scan one host, a tag or the whole fleet, now or on a schedule. |
| 📊 | **Scores and results** | Per-host score, per-check PASS / FAIL / ERROR, redacted output for operators and admins, CSV export. |
| 🛡️ | **ClusterMAX** | Run the ClusterMAX audit on a scanner host, with an uploaded kubeconfig kept encrypted on the manager. |
| 🧾 | **Audit trail** | Every action is hash-chained and shipped to an external sink. |

**Not in v1:** network or agentless scanning, Windows or macOS, CVE matching, automatic remediation, a signed APT repository, OIDC and a policy editor.

## How it works

```mermaid
sequenceDiagram
    autonumber
    actor Admin
    participant M as Manager
    participant A as Agent (on a host)
    Admin->>M: Create enrolment token (bse_…)
    Admin->>A: Install the .deb with the token
    A->>M: Enrol
    Admin->>M: Approve the request
    loop every 5 minutes
        A->>M: Heartbeat
    end
    A->>M: Pull jobs (inventory, scans)
    A->>A: Run checks in the sandboxed runner, redact output
    A->>M: Upload results
    Admin->>M: View hosts, packages, scores
```

- Each agent has its own `bsa_` token. An enrolment token (`bse_`) may be shared by many installs.
- Checks run as the unprivileged `bitscan-runner` user in a sandbox. Output is redacted **on the host** before it leaves.
- Jobs are built only from the checks of enabled policies. There is no ad-hoc command.

## Set it up

You need two kinds of machine. Do the steps in order.

```mermaid
flowchart TD
    S0["0 · Prepare"] --> S1["1 · Download and verify"]
    S1 --> S2["2 · Certificates"]
    S2 --> S3["3 · Audit sink"]
    S3 --> S4["4 · Install the manager"]
    S4 --> S5["5 · First admin and TOTP"]
    S5 --> S6["6 · Enrolment token"]
    S6 --> S7["7 · Install an agent"]
    S7 --> S8["8 · Approve the host"]
    S8 --> S9["9 · Load a policy and scan"]
```

Two ways to do steps 2 to 4 and 7:

| Path | Use it when | How |
|---|---|---|
| **Script** | Lab or first install | [`deploy/scripts/bitscan-setup.sh`](deploy/scripts/bitscan-setup.sh), modes `ca`, `sink`, `manager`, `agent` |
| **Runbook** | Production, or you want to see each command | [`manager-install.md`](deploy/runbooks/manager-install.md) and [`agent-install.md`](deploy/runbooks/agent-install.md) |

The commands below use the script. Each script mode runs the matching runbook sections. Never put a password, token or DSN on a command line or in an environment variable.

### 0. Prepare

| You need | Details |
|---|---|
| Manager host | Ubuntu 24.04, amd64, systemd, NTP-synced (`timedatectl` shows `System clock synchronized: yes`). It ships Python 3.12 and PostgreSQL 16. Ubuntu 22.04 cannot be a manager host. |
| Manager address | An IP address or DNS name. Agents and browsers connect to TCP **8443**, so open it to them. No CA or DNS name is needed. |
| Audit sink | A host that receives every audit entry: `syslog+tls://sink.example:6514` or an HTTPS intake. |
| Agent hosts | Ubuntu 22.04 or 24.04, amd64, cgroup v2 (`stat -fc %T /sys/fs/cgroup` prints `cgroup2fs`), NTP-synced, outbound HTTPS to the manager. |
| Admin workstation | `openssl`, and a browser plus an authenticator app for TOTP. |

> **The steps below, without a CA, need release 0.8.0 or later.** Release 0.7.0 accepts only certificates that verify against a CA: with it, make the certificates in step 2 and pass the `--ca` and `--sink-ca` options. The setup script stops if the files are too old for the options.

### 1. Download and verify the release

From the release page, download into one folder:

- Manager: `bitscan_manager-0.8.2-py3-none-any.whl`, `bitscan-manager-0.8.2-requirements.txt` and the four unit files (`bitscan-manager.service`, `bitscan-manager-migrate.service`, `bitscan-manager-maintain.service`, `bitscan-manager-maintain.timer`).
- Agent: `bitscan-agent_0.8.2-1_amd64.deb`.

Copy the `SHA256SUMS` **text from the release notes** into a file named `SHA256SUMS` next to them. Do not use the `SHA256SUMS` file attached to the release: it comes from the same host as the downloads.

```sh
sha256sum -c --ignore-missing SHA256SUMS     # every file must say OK
```

There is no signed APT repository, so this check is the only verification.

### 2. Certificates (optional)

**Skip this step for the simple setup.** All connections use TLS, but no CA is needed: the manager and the sink make self-signed certificates, agents accept whatever certificate the manager shows and store nothing, and the manager records the sink's key on its first connection. Browsers show a warning for a self-signed certificate.

For a web UI without a browser warning, use a certificate from your organisation's CA, or make a lab CA **on your workstation, not on a Bitscan host**:

```sh
deploy/scripts/bitscan-setup.sh ca --dir lab mgr.example sink.example
```

This writes `manager-ca.pem`, `manager-ca.key` (keep it off every Bitscan host) and a key and certificate per name. For a CA-issued certificate, follow [`manager-install.md`](deploy/runbooks/manager-install.md) section 1.1.

### 3. Set up the audit sink

On the sink host (Ubuntu 24.04), as root. Skip this if you use an HTTPS intake.

```sh
sudo deploy/scripts/bitscan-setup.sh sink --name <sink address> --allow <manager address>
```

It installs rsyslog with TLS on TCP 6514, writes entries to `/var/log/bitscan-audit.log` and allows only the manager's address. To use a certificate from step 2, add `--cert`, `--key` and `--ca`.

### 4. Install the manager

On the manager host, as root, with the release files in `release/`:

```sh
sudo deploy/scripts/bitscan-setup.sh manager \
    --name <manager address> --sink syslog+tls://<sink address>:6514 \
    --release-dir release/ --admin alice
```

To use certificates from step 2, add `--cert`, `--key` and `--ca` for the manager, and `--sink-ca` for the sink.

What it does, in order:

```mermaid
flowchart LR
    A["Check the sink<br/>over TLS"] --> B["PostgreSQL 16<br/>roles, TLS-only"]
    B --> C["User + folders"]
    C --> D["Config + secrets<br/>data key"]
    D --> E["Python venv<br/>hash-checked"]
    E --> F["systemd units"]
    F --> G["Migrate schema"]
    G --> H["Start manager<br/>+ first admin"]
```

- It is safe to run again. Secrets already set, including the **data key**, are kept.
- **Back up `/etc/bitscan/secrets/data.key` now, offline, apart from your database backups.** It encrypts every TOTP seed and uploaded kubeconfig. If it is lost, every user's TOTP must be reset and every kubeconfig uploaded again.
- It asks for the admin's password at a prompt (12 to 1,024 characters).

Check that the manager is up:

```sh
sudo curl --cacert /etc/bitscan/secrets/tls.crt https://<manager address>:8443/readyz     # {"status":"ok"}
```

A 503 names the failed check: `db`, `migrations` or `system_schedule`. Details: `sudo journalctl -u bitscan-manager`.

### 5. Sign in and enrol TOTP

1. Open `https://<manager address>:8443/`. With a self-signed certificate the browser warns: check that you are on the right address, then continue. With a lab CA, add `manager-ca.pem` to the browser first.
2. Sign in as the admin. You see only the TOTP page.
3. Press **Start**, scan the QR code with an authenticator app, enter a code and press **Confirm**.

Sensitive actions (approving hosts, creating tokens, managing users) need this TOTP-verified session. API tokens are refused for them.

### 6. Create an enrolment token

**Enrolment tokens** → create one. The defaults give a single-use token valid for 24 hours. The `bse_…` token is shown **once**: copy it.

| Field | Range | Advice |
|---|---|---|
| `max_uses` | 1 to 10,000 | One per host where you can; the host count for a scripted rollout |
| Expiry | 1 to 720 hours, or none | Keep it short; no expiry is for automated VM builds and raises an alert |
| `allowed_cidrs` | up to 64 networks | Set it on shared tokens |
| `auto_approve` | off by default | Leave off unless you need it; it raises an alert |

### 7. Install an agent

On each agent host, as root, with `bitscan-agent_0.8.2-1_amd64.deb` and `SHA256SUMS` in `release/`:

```sh
sudo deploy/scripts/bitscan-setup.sh agent --host <manager address> --release-dir release/
```

It checks the host and the manager's TLS, verifies the `.deb`, and installs it. The token is asked at a **hidden prompt**. Options: `--port` if the manager does not use 8443, `--pin <64-hex>` makes the agent accept only that manager key, `--ca manager-ca.pem` makes it verify the manager by its CA (without either, the manager is not checked), `--token-file FILE` reads the token from a file you then delete, `--manager-ip ADDR` adds an `/etc/hosts` line if the name does not resolve.

> Hosts cloned from one image share `/etc/machine-id` and enrol as a re-enrolment of the first. Regenerate it on each clone **before** installing, and never install the agent in the template image ([`agent-install.md`](deploy/runbooks/agent-install.md) section 1).

Check it:

```sh
systemctl is-active bitscan-agent.service bitscan-runner.socket
sudo journalctl -u bitscan-agent -n 20
```

### 8. Approve the host

**Enrolment requests** → find the host → **Approve** (needs the TOTP session). Without `auto_approve` the agent keeps retrying until you do. An approved host gets its first inventory job straight away, then appears under **Hosts** with its packages.

```mermaid
stateDiagram-v2
    [*] --> awaiting_approval: agent enrols
    awaiting_approval --> enrolled: admin approves
    awaiting_approval --> decommissioned: admin rejects
    enrolled --> offline: no heartbeat for 30 min
    offline --> enrolled: heartbeat returns
    offline --> decommissioned: after decommission_after_days (7)
```

### 9. Load a policy and run a scan

Sample profiles are in [`bits/samples/`](bits/samples/): CIS Ubuntu 22.04 and 24.04 Level 1 (server), GPU baseline and ClusterMAX. Their CIS control numbers are not yet confirmed against the benchmark.

1. **Upload policy** (admin): choose a `.bit` file and press **Upload**. It is live at once. Or copy it into `/var/lib/bitscan/bits/` on the manager and it is imported within seconds.
2. **Profiles**: open the profile and make sure it is **Enabled**.
3. **Run scan** (operator or admin): pick the profile and a target (hosts, tags or every host).
4. **Scans** → open the scan to see each host's score and every check. Operators and admins can see the redacted output; viewers cannot.

You are done. Package search and schedules are in the web UI.

## Roles

```mermaid
flowchart LR
    V["viewer<br/>read results, no output"] --> O["operator<br/>+ run scans, schedules, see output"] --> AD["admin<br/>+ policies, enrolment, users, settings"]
```

| Page | viewer | operator | admin |
|---|:-:|:-:|:-:|
| Hosts, Package search, Profiles, Scans, results | ✅ | ✅ | ✅ |
| Run scan, Schedules, raw check output | | ✅ | ✅ |
| Upload policy, Import history, Rebuild catalog | | | ✅ |
| Enrolment tokens and requests, users, settings | | | ✅ |

## Something wrong?

| Symptom | Look at |
|---|---|
| `readyz` answers 503 | `db`: DSNs and `pg_hba.conf`. `migrations`: run `sudo systemctl start bitscan-manager-migrate`. Logs: `sudo journalctl -u bitscan-manager` |
| Agent install stops with `bitscan-agent: …` | The table in [`agent-install.md`](deploy/runbooks/agent-install.md) section 5, then `sudo dpkg --configure bitscan-agent` |
| Host never appears | An admin has not approved it, or the token expired or ran out of uses |
| Every check says `runner_unavailable` | Usually not cgroup v2, or a local change to a unit: [`agent-install.md`](deploy/runbooks/agent-install.md) section 9 |
| Agent logs a clock problem | Turn on NTP. The manager alerts on skew over 5 minutes |
| Host was revoked or its token expired | Re-enrol with `sudo dpkg-reconfigure bitscan-agent` and a new token |

## Upgrade and operate

- **Order:** upgrade the manager first (migrate, then restart), then the agents. A manager supports agents of its own version and the one before.
- Upgrades, certificate replacement, backups and the monthly restore test: [`manager-operations.md`](deploy/runbooks/manager-operations.md).
- Moving agents from a host name to IP addresses: [`manager-by-ip.md`](deploy/runbooks/manager-by-ip.md).

## Develop

You need Python 3.12, Node.js 24, Go, and Docker for the PostgreSQL tests (on Windows, Docker Engine in WSL2).

```sh
python -m venv manager/.venv
manager/.venv/bin/python -m pip install --require-hashes -r manager/requirements-dev.txt   # Windows: Scripts/python.exe
manager/.venv/bin/python -m pip install --no-deps --no-build-isolation -e manager
(cd web && npm ci --ignore-scripts && npm run build)
```

CI gates: `ruff check manager && ruff format --check manager`, `mypy --strict manager`, `gofmt -l agent`, `golangci-lint run ./...`, `npm run lint && npm run typecheck`.

```text
manager/   FastAPI app, services, migrations, CLI      agent/    Go agent, runner, capread helper
web/       React + TypeScript UI                       bits/     sample .bit policies
deploy/    systemd units, .deb, runbooks, setup script docs/     specs and reference
```

## More

| For | Read |
|---|---|
| Configuration, database, API, policies, scans, scheduler, retention | [`docs/REFERENCE.md`](docs/REFERENCE.md) |
| Design and rules | [`docs/spec/Technical_Specification.md`](docs/spec/Technical_Specification.md) |
| The `.bit` file format | [`docs/spec/bit_Schema_Reference.md`](docs/spec/bit_Schema_Reference.md) |
| Working in this repo | [`.claude/CLAUDE.md`](.claude/CLAUDE.md) |
