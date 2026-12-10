"""TS §3.4, §5.2 (owner decision 2026-12-10): process and listening-socket inventory.

- os_info gains processes_reported_at, sockets_reported_at, processes_truncated
  and sockets_truncated; inventory_snapshot gains sockets_added and
  sockets_removed. The spec lists them after collected_at, the last column of
  each table (#156), so ADD COLUMN appends them in spec order and existing rows
  take the defaults.
- agent_listen_socket and agent_process with their indexes, verbatim from
  TS §5.2. bitscan_app gets SELECT and INSERT through the default privileges,
  and UPDATE and DELETE here (both tables hold current state and are replaced
  on upload). bitscan_retention only reads them through the default privileges:
  neither table has a retention rule (TS §5.3).
"""

# ruff: noqa: E501 - the TS §5.2 DDL lines are kept verbatim
from alembic import op

revision: str = "m0009"
down_revision: str | None = "m0008"
branch_labels: str | None = None
depends_on: str | None = None

STATEMENTS: tuple[str, ...] = (
    """
ALTER TABLE os_info
  ADD COLUMN processes_reported_at TIMESTAMPTZ,       -- null: never reported (agent older than 0.7.0)
  ADD COLUMN sockets_reported_at   TIMESTAMPTZ,
  ADD COLUMN processes_truncated   BOOLEAN NOT NULL DEFAULT false,
  ADD COLUMN sockets_truncated     BOOLEAN NOT NULL DEFAULT false;
""",
    """
ALTER TABLE inventory_snapshot
  ADD COLUMN sockets_added   JSONB NOT NULL DEFAULT '[]',   -- [{protocol, address, port}]
  ADD COLUMN sockets_removed JSONB NOT NULL DEFAULT '[]';
""",
    """
CREATE TABLE agent_listen_socket (       -- current state, replaced on upload (§3.4)
  agent_id      UUID        NOT NULL REFERENCES agent(agent_id) ON DELETE CASCADE,
  protocol      VARCHAR(4)  NOT NULL CHECK (protocol IN ('tcp','udp')),
  address       INET        NOT NULL,      -- 0.0.0.0 or :: for a wildcard bind
  port          INTEGER     NOT NULL CHECK (port BETWEEN 0 AND 65535),
  uid           BIGINT      NOT NULL,
  user_name     VARCHAR(64),               -- resolved on the host; null if unknown
  inode         BIGINT      NOT NULL,
  first_seen_at TIMESTAMPTZ NOT NULL,
  last_seen_at  TIMESTAMPTZ NOT NULL,
  PRIMARY KEY (agent_id, protocol, address, port, inode)
);
""",
    """
CREATE INDEX ix_agent_listen_socket_port ON agent_listen_socket (port, protocol);
""",
    """
CREATE TABLE agent_process (             -- current state, replaced on upload (§3.4)
  agent_id      UUID        NOT NULL REFERENCES agent(agent_id) ON DELETE CASCADE,
  pid           INTEGER     NOT NULL,
  ppid          INTEGER     NOT NULL,
  uid           BIGINT      NOT NULL,
  user_name     VARCHAR(64),
  comm          VARCHAR(16) NOT NULL,      -- kernel limit is 15 bytes
  started_at    TIMESTAMPTZ NOT NULL,
  systemd_unit  VARCHAR(255),
  PRIMARY KEY (agent_id, pid)
);
""",
    """
CREATE INDEX ix_agent_process_comm_trgm ON agent_process USING gin (comm gin_trgm_ops);
""",
    """
GRANT UPDATE ON agent_process, agent_listen_socket TO bitscan_app;
""",
    """
GRANT DELETE ON agent_process, agent_listen_socket TO bitscan_app;
""",
)


def upgrade() -> None:
    for statement in STATEMENTS:
        op.execute(statement)


def downgrade() -> None:
    raise NotImplementedError("forward-only (TS §5.3)")
