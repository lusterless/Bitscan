# Proposal: processes and listening ports in the agent inventory

Status: **approved by the owner 2026-12-10 (all recommendations, D1–D7 and Q1–Q3; see `work/decisions.md`)**. Written into the spec (TS §1.1, §2.3, §3.3, §3.4, §5, §6.1, §6.2, §6.5, §7.5, §8.1, §8.3) as release 0.7.0; code follows the
planner's breakdown.
Date: 2026-12-10. Requested by the owner ("option 2": inventory data, searchable across the fleet).

The spec (TS §3.4) defines the inventory as `os_info` and the `dpkg` list only. This proposal adds two more data sets:
**listening sockets** and **running processes**. Section A lists the decisions only the owner can make. Each one
has a recommendation. Section B is the proposed spec text, written to match the recommendations.

---

## A. Decisions for the owner

| # | Question | Options | Recommendation |
| --- | --- | --- | --- |
| D1 | Are processes and ports part of the **mandatory** inventory (G2: cannot be disabled by any user, role, API call or agent option)? | (a) Mandatory, same as packages. (b) On by default, an admin setting can turn it off fleet-wide. | **(a)**. It needs no new setting and stays consistent with G2. Option (b) would add the first inventory "off switch", which the security rules forbid today (TS §3.4, §6.2). |
| D2 | Which process fields are collected? A process **command line** often holds passwords, tokens and connection strings (`mysql -pSecret`, `--token=…`). Inventory upload has no redaction today. | (a) No command lines: pid, parent pid, user, name (`comm`), start time and systemd unit. (b) Command lines, redacted with the fleet redaction patterns. (c) Full command lines. | **(a)**. Redaction only removes what its patterns match (TS §8.1). Putting command lines into a table every viewer can search would leak secrets. If they are wanted later, they belong in a compliance plugin, whose output only operators and admins see. |
| D3 | Should a listening port show **which process owns it**? `bitscan-agent` runs as the unprivileged `bitscan` user with no capabilities. It can list every listening socket and the **user** that owns it, but the kernel shows the owning **process** only to root or a holder of `CAP_SYS_PTRACE`. | (a) Show the port, address, protocol, owning user and socket inode, but not the pid or process name. (b) Add a fixed `listening_sockets` request to the `bitscan-capread` helper and give it `CAP_SYS_PTRACE`. (c) Run collection as root. | **(a)** for this release. (b) widens a privileged helper and changes TS §3.7, which needs its own security review. (c) contradicts "Collection runs in `bitscan-agent` (no root or runner needed)" (TS §3.4). The owning user (e.g. `postgres`, `www-data`, `root`) already answers most "what is this?" questions. |
| D4 | Keep **history** of processes and ports? | (a) Current state only, replaced on every upload. (b) Also record added and removed ports in `inventory_snapshot`, the way packages are. (c) Full history. | **(b) for ports, (a) for processes**. A new listening port is a useful security signal, and the change set is small. Processes change on every upload (pids, short-lived jobs), so their history would be noise. |
| D5 | Who can **see and search** the data? | (a) viewer and above, like packages. (b) operator and above. | **(a)**, provided D2 is (a). Without command lines this data is no more sensitive than the package list. With command lines it must be (b). |
| D6 | **Alerts**? | (a) None. (b) Alert when a host opens a listening port on a non-loopback address that it has not listened on in the last 30 days. | **(a)** for now. (b) needs a tuning and allow-list design of its own. Ports search plus D4 history is enough to start. |
| D7 | **Version and compatibility.** Manager N must accept agents N and N−1 (TS §8.7), and agent N runs against manager N−1 (`compat-b`). | Proposed: the new fields are **optional** in the upload. An older agent's upload leaves the host's process and port tables untouched and marked "not reported". Agent N sends the fields only when the manager's heartbeat answer reports a manager version that supports them. | As proposed. Please confirm the release number (next minor after the current one). |

Spec questions found while drafting (not owner policy, but need an answer):

- Q1. Should UDP sockets count as "listening"? Proposed: yes, unconnected UDP sockets (state `UNCONN`) bound to a port, as `ss -uln` shows them.
- Q2. Should sockets inside other network namespaces (containers) be included? Proposed: no. Only the host's network namespace (the one `bitscan-agent` runs in) is collected, and the UI says so.
- Q3. Are kernel threads (children of pid 2) listed? Proposed: no.

---

## B. Proposed spec text

The text below follows the recommendations in section A. Section and line references are to the current
`docs/spec/Technical_Specification.md`.

### B1. TS §1.1, G2 (replace)

> | G2 | The manager collects `os_info`, the full `dpkg` package list, the host's listening sockets and its running processes from every agent on a fixed schedule. This collection is mandatory and cannot be disabled by any user, role or API call. |

### B2. TS §3.4, table (add two rows)

> | Listening sockets | Netlink `sock_diag` (as `ss -H -tuln -e`): TCP sockets in `LISTEN` and UDP sockets in `UNCONN` bound to a port, IPv4 and IPv6, in the host network namespace. Per socket: protocol, local address, port, owning uid and socket inode. The owning process is **not** collected (the agent cannot see it without privilege). |
> | Processes | `/proc/<pid>/stat`, `status` and `cgroup`, user-space processes only (kernel threads excluded). Per process: pid, parent pid, uid, `comm` (the 15-character name), start time and the systemd unit from its cgroup path, if any. The command line and environment are **never** read or sent. |

### B3. TS §3.4, bullets (add)

> - Processes and listening sockets are collected in the same run as `os_info` and packages, also for unscheduled (dpkg-triggered) uploads. A source that fails is reported in `os_info.raw.errors` and its list is sent as `null`. The manager then keeps the previous rows and does not mark them as current.
> - Upload limits (in addition to the above): ≤ 5,000 processes and ≤ 2,000 listening sockets. Over a limit, the agent keeps the first entries ordered by pid or by (protocol, port) and sets `truncated: true`. The manager stores them and shows the host as truncated. Over-limit uploads from a modified agent get 422.
> - On every upload that includes them, the manager replaces the host's `agent_process` and `agent_listen_socket` rows. If the set of `(protocol, address, port)` differs from the last snapshot, it records the added and removed sockets in `inventory_snapshot.sockets_added` and `sockets_removed`.

### B4. TS §5.1, table map (change the Inventory row)

> | Inventory | `os_info`, `package`, `agent_package`, `inventory_snapshot`, `agent_process`, `agent_listen_socket` | Agent collection | No |

### B5. TS §5.2, DDL (add after `inventory_snapshot`)

```sql
CREATE TABLE agent_listen_socket (
  agent_id     UUID        NOT NULL REFERENCES agent(agent_id) ON DELETE CASCADE,
  protocol     VARCHAR(4)  NOT NULL CHECK (protocol IN ('tcp','udp')),
  address      INET        NOT NULL,        -- 0.0.0.0 / :: for wildcard
  port         INTEGER     NOT NULL CHECK (port BETWEEN 0 AND 65535),
  uid          INTEGER     NOT NULL,
  user_name    VARCHAR(64),                 -- resolved on the host; null if unknown
  inode        BIGINT      NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at  TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (agent_id, protocol, address, port, inode)
);
CREATE INDEX ix_agent_listen_socket_port ON agent_listen_socket (port, protocol);

CREATE TABLE agent_process (
  agent_id     UUID        NOT NULL REFERENCES agent(agent_id) ON DELETE CASCADE,
  pid          INTEGER     NOT NULL,
  ppid         INTEGER     NOT NULL,
  uid          INTEGER     NOT NULL,
  user_name    VARCHAR(64),
  comm         VARCHAR(16) NOT NULL,        -- kernel limit is 15 bytes
  started_at   TIMESTAMPTZ NOT NULL,
  systemd_unit VARCHAR(255),
  PRIMARY KEY (agent_id, pid)
);
CREATE INDEX ix_agent_process_comm_trgm ON agent_process USING gin (comm gin_trgm_ops);

ALTER TABLE inventory_snapshot
  ADD COLUMN sockets_added   JSONB NOT NULL DEFAULT '[]',
  ADD COLUMN sockets_removed JSONB NOT NULL DEFAULT '[]';

ALTER TABLE os_info
  ADD COLUMN processes_reported_at TIMESTAMPTZ,   -- null: never reported (older agent)
  ADD COLUMN sockets_reported_at   TIMESTAMPTZ,
  ADD COLUMN processes_truncated   BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN sockets_truncated     BOOLEAN NOT NULL DEFAULT false;
```

Grants (add to the existing statements; `inventory_snapshot` is already in the retention list):

```sql
GRANT UPDATE ON agent_process, agent_listen_socket TO bitscan_app;
GRANT DELETE ON agent_process, agent_listen_socket TO bitscan_app;
```

(The `ALTER TABLE` lines are written into the TS §5.2 `CREATE TABLE` statements in the spec. The migration is a
new forward-only Alembic revision.)

### B6. TS §5.3, retention (add)

> `agent_process` and `agent_listen_socket` hold current state only and are replaced on upload; they are not retained separately. Socket history lives in `inventory_snapshot` (180 days).

### B7. TS §6.2, route table (add)

> | GET | `/agents/{id}/processes` | Processes on one host (as last reported, with `processes_reported_at`) | viewer |
> | GET | `/agents/{id}/sockets` | Listening sockets on one host | viewer |
> | GET | `/sockets/search`, `/sockets/search.csv` | Fleet-wide listening-socket search (§7.5), JSON or CSV | viewer |
> | GET | `/processes/search`, `/processes/search.csv` | Fleet-wide process search by name (§7.5), JSON or CSV | viewer |

### B8. TS §6.5, inventory body (extend)

> `PUT /agent/{id}/inventory[?job_id=…]`, body as before plus two optional members:
> `"listen_sockets": { "truncated": false, "items": [ { "protocol", "address", "port", "uid", "user_name", "inode" } ] } | null`,
> `"processes": { "truncated": false, "items": [ { "pid", "ppid", "uid", "user_name", "comm", "started_at" (RFC 3339), "systemd_unit" } ] } | null`.
> If a member is missing, the agent is an older version. If it is `null`, the source failed. In both cases the manager keeps the previous rows.
> Agents send these members only to a manager whose heartbeat answer has `server_version` ≥ <release>.
> **New field:** the heartbeat answer today carries only configuration and the server time (TS §3.3), so this adds `server_version` to it (TS §3.3 and §6.5). An answer without it means an older manager.

### B9. TS §7.5 (new): socket and process search

> `GET /api/v1/sockets/search`: `port` (exact, or `from`–`to`), `protocol`, `address` (`any`, `loopback`, `non_loopback`, or exact), `user`, plus the host filters of §7.1 (`os`, `tag`, `host`, `agent_id`) and `group_by` = `port` (host count per port and protocol) or `host`. Row: `{ "protocol", "address", "port", "user_name", "agent_id", "hostname", "last_seen_at" }`.
> `GET /api/v1/processes/search`: `q` (substring on `comm`, ≥ 3 characters) or `name` (exact), `user`, `unit`, the host filters, and `group_by` = `name` or `host`.
> Same paging, AND-combined filters and CSV escaping as §7.1 and §6.3. Target: under 1 s for 10,000 hosts × 300 processes × 50 sockets.
> UI: host page gets "Processes" and "Listening ports" tabs, which show the time each was last reported and "Not reported by this agent version" when null. The Ports tab marks sockets added since the previous snapshot. The fleet search page gets a "Ports" and a "Processes" mode.

### B10. TS §8.1 (add to accepted risks / controls)

> Process and socket inventory is visible to every viewer. It contains process names, owning users, systemd units and listening addresses, never command lines or environments. It shows an attacker who holds a viewer account which services run where. This is accepted, on the same terms as the package list.

### B11. TS §8.3, tests (add)

> Inventory, processes and sockets: the agent never reads `/proc/<pid>/cmdline` or `environ` (canary secret in a test process's command line and environment, absent from the upload and the spool); kernel threads excluded; limits and `truncated`; `null` on a failed source keeps previous rows; an upload without the members (agent N−1) leaves rows untouched; socket added/removed in `inventory_snapshot`; viewer can search, filters and CSV escaping; `compat-a` and `compat-b` runs.

---

## C. Rough work breakdown (after approval)

Sized to the micro-task rule (about 200 lines or fewer, at most 5 files each). The planner turns these into REQ and TASK ids.

1. Migration: tables, columns, grants (manager/db).
2. Agent: socket collector via netlink `sock_diag` (agent/internal/inventory), with unit tests on fixtures.
3. Agent: process collector from `/proc` (agent/internal/inventory); canary test that command lines are never read.
4. Agent: upload members, limits, version gate on `server_version`.
5. Manager: Pydantic models and ingestion (services/inventory, repositories), N−1 handling, snapshot diff.
6. Manager: host routes `/agents/{id}/processes`, `/agents/{id}/sockets`.
7. Manager: `/sockets/search` and `/processes/search`, plus CSV (services/packages or a new services/hostdata).
8. Web: host page tabs.
9. Web: fleet search modes.
10. Tests: e2e and compat runs (tester).

No change to the runner, `bitscan-capread`, the systemd units or `.deb` permissions is needed with recommendations D1–D3.
