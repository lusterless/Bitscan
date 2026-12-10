"""TASK-264: migration m0009, process and listening-socket inventory (TP-M12-03).

Checks CHK-M12-105 to CHK-M12-112 of tests/m12/test-plan.md (REQ-293, REQ-310
(3)). Expected values come from TS §5.2 (os_info and inventory_snapshot columns,
agent_listen_socket, agent_process, the privileges block), §5.3 (retention,
roles, forward-only), #156 (a) (the six columns appended after collected_at,
decisions 2026-12-10), never from the migration. G19 itself is
test_schema_diff.py; this file adds the explicit column-order, grant, upgrade
and constraint probes.
"""

import ast
import hashlib
import uuid
from collections.abc import Iterator
from contextlib import contextmanager
from pathlib import Path
from typing import Any

import psycopg
import pytest
import re2  # type: ignore[import-untyped]

from .conftest import Conn, PgServer, migrate_to, run_cli, write_dsn_file

BM = Path(__file__).resolve().parents[1] / "bitscan_manager"
MIGRATION = BM / "db" / "migrations" / "versions" / "m0009_process_socket_inventory.py"

OS_INFO_NEW = (
    ("processes_reported_at", "timestamp with time zone", "YES", None),
    ("sockets_reported_at", "timestamp with time zone", "YES", None),
    ("processes_truncated", "boolean", "NO", "false"),
    ("sockets_truncated", "boolean", "NO", "false"),
)
SNAPSHOT_NEW = (
    ("sockets_added", "jsonb", "NO", "'[]'::jsonb"),
    ("sockets_removed", "jsonb", "NO", "'[]'::jsonb"),
)
SOCKET_COLS = (
    ("agent_id", "uuid", "NO"),
    ("protocol", "character varying(4)", "NO"),
    ("address", "inet", "NO"),
    ("port", "integer", "NO"),
    ("uid", "bigint", "NO"),
    ("user_name", "character varying(64)", "YES"),
    ("inode", "bigint", "NO"),
    ("first_seen_at", "timestamp with time zone", "NO"),
    ("last_seen_at", "timestamp with time zone", "NO"),
)
PROCESS_COLS = (
    ("agent_id", "uuid", "NO"),
    ("pid", "integer", "NO"),
    ("ppid", "integer", "NO"),
    ("uid", "bigint", "NO"),
    ("user_name", "character varying(64)", "YES"),
    ("comm", "character varying(16)", "NO"),
    ("started_at", "timestamp with time zone", "NO"),
    ("systemd_unit", "character varying(255)", "YES"),
)
NEW_TABLES = ("agent_listen_socket", "agent_process")


# ------------------------------------------------------------------ helpers


def columns(conn: Conn, table: str) -> list[tuple[Any, ...]]:
    return conn.execute(
        "SELECT a.attname::text, format_type(a.atttypid, a.atttypmod),"
        " CASE WHEN a.attnotnull THEN 'NO' ELSE 'YES' END,"
        " pg_get_expr(d.adbin, d.adrelid)"
        " FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid"
        " JOIN pg_namespace n ON n.oid = c.relnamespace"
        " LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum"
        " WHERE n.nspname = 'public' AND c.relname = %s AND a.attnum > 0"
        " AND NOT a.attisdropped ORDER BY a.attnum",
        (table,),
    ).fetchall()


@contextmanager
def rolled_back(conn: Conn) -> Iterator[Conn]:
    """Everything inside is undone: the session database is shared."""
    with conn.transaction(force_rollback=True):
        yield conn


def sqlstate(conn: Conn, statement: str, params: tuple[Any, ...] = ()) -> str | None:
    """Run one statement in a savepoint; its SQLSTATE, or None on success."""
    try:
        with conn.transaction():
            conn.execute(statement, params)
    except psycopg.Error as exc:
        return exc.sqlstate
    return None


def insert_agent(conn: Conn) -> uuid.UUID:
    agent_id = uuid.uuid4()
    conn.execute(
        "INSERT INTO agent (agent_id, machine_id, hostname, agent_version,"
        " token_hash, token_issued_at, token_expires_at)"
        " VALUES (%s, %s, 'm12-host', '0.7.0-1', %s, now(), now() + interval '1 day')",
        (agent_id, agent_id.hex, hashlib.sha256(agent_id.bytes).hexdigest()),
    )
    return agent_id


SOCKET_INSERT = (
    "INSERT INTO agent_listen_socket (agent_id, protocol, address, port, uid,"
    " user_name, inode, first_seen_at, last_seen_at)"
    " VALUES (%s, %s, %s, %s, %s, %s, %s, now(), now())"
)
PROCESS_INSERT = (
    "INSERT INTO agent_process (agent_id, pid, ppid, uid, user_name, comm,"
    " started_at, systemd_unit) VALUES (%s, %s, %s, %s, %s, %s, %s, %s)"
)
T0 = "2026-12-10T00:00:00+00:00"


# ---------------------------------------------------------------- CHK-M12-105


@pytest.mark.pg
def test_os_info_and_snapshot_columns_are_appended_in_spec_order(
    migrated_db: PgServer,
) -> None:
    """#156 (a): after collected_at, the last column of each table, in TS §5.2
    order, with the spec types, nullability and defaults."""
    with migrated_db.connect("bitscan_migrate") as conn:
        os_cols = columns(conn, "os_info")
        snap_cols = columns(conn, "inventory_snapshot")
    names = [c[0] for c in os_cols]
    assert names[-5] == "collected_at", names
    assert tuple(tuple(c) for c in os_cols[-4:]) == OS_INFO_NEW
    snames = [c[0] for c in snap_cols]
    assert snames[-3] == "collected_at", snames
    assert tuple(tuple(c) for c in snap_cols[-2:]) == SNAPSHOT_NEW


@pytest.mark.pg
@pytest.mark.parametrize(
    ("table", "expected"),
    [("agent_listen_socket", SOCKET_COLS), ("agent_process", PROCESS_COLS)],
)
def test_new_tables_have_the_spec_columns(
    migrated_db: PgServer, table: str, expected: tuple[tuple[str, str, str], ...]
) -> None:
    with migrated_db.connect("bitscan_migrate") as conn:
        got = tuple((c[0], c[1], c[2]) for c in columns(conn, table))
    assert got == expected


@pytest.mark.pg
def test_new_keys_checks_and_indexes(migrated_db: PgServer) -> None:
    with migrated_db.connect("bitscan_migrate") as conn:
        cons = {
            (r[0], r[1], r[2])
            for r in conn.execute(
                "SELECT c.relname::text, k.contype::text, pg_get_constraintdef(k.oid)"
                " FROM pg_constraint k JOIN pg_class c ON c.oid = k.conrelid"
                " WHERE c.relname = ANY(%s)",
                (list(NEW_TABLES),),
            ).fetchall()
        }
        idx = dict(
            conn.execute(
                "SELECT indexname::text, indexdef FROM pg_indexes"
                " WHERE tablename = ANY(%s)",
                (list(NEW_TABLES),),
            ).fetchall()
        )
    assert (
        "agent_listen_socket",
        "p",
        "PRIMARY KEY (agent_id, protocol, address, port, inode)",
    ) in cons
    assert ("agent_process", "p", "PRIMARY KEY (agent_id, pid)") in cons
    fks = {(t, d) for t, k, d in cons if k == "f"}
    assert fks == {
        (t, "FOREIGN KEY (agent_id) REFERENCES agent(agent_id) ON DELETE CASCADE")
        for t in NEW_TABLES
    }
    checks = sorted(d for t, k, d in cons if k == "c")
    assert len(checks) == 2, checks
    assert any("protocol" in d and "'tcp'" in d and "'udp'" in d for d in checks)
    assert any("port >= 0" in d and "port <= 65535" in d for d in checks)
    assert set(idx) == {
        "agent_listen_socket_pkey",
        "agent_process_pkey",
        "ix_agent_listen_socket_port",
        "ix_agent_process_comm_trgm",
    }
    assert idx["ix_agent_listen_socket_port"].endswith("USING btree (port, protocol)")
    assert idx["ix_agent_process_comm_trgm"].endswith("USING gin (comm gin_trgm_ops)")


# ---------------------------------------------------------- CHK-M12-106, -107


@pytest.mark.pg
def test_app_may_select_insert_update_delete_the_new_tables(
    migrated_db: PgServer, app_conn: Conn
) -> None:
    with rolled_back(app_conn) as conn:
        agent = insert_agent(conn)
        for table in NEW_TABLES:
            assert sqlstate(conn, f"SELECT 1 FROM {table} LIMIT 1") is None  # noqa: S608
        assert (
            sqlstate(conn, SOCKET_INSERT, (agent, "tcp", "0.0.0.0", 22, 0, "root", 7))  # noqa: S104
            is None
        )
        assert (
            sqlstate(
                conn, PROCESS_INSERT, (agent, 1, 0, 0, "root", "systemd", T0, None)
            )
            is None
        )
        assert (
            sqlstate(
                conn,
                "UPDATE agent_listen_socket SET last_seen_at = now(), uid = 1"
                " WHERE agent_id = %s",
                (agent,),
            )
            is None
        )
        assert (
            sqlstate(
                conn,
                "UPDATE agent_process SET comm = 'init' WHERE agent_id = %s",
                (agent,),
            )
            is None
        )
        assert (
            sqlstate(
                conn, "DELETE FROM agent_listen_socket WHERE agent_id = %s", (agent,)
            )
            is None
        )
        assert (
            sqlstate(conn, "DELETE FROM agent_process WHERE agent_id = %s", (agent,))
            is None
        )


@pytest.mark.pg
@pytest.mark.parametrize(
    "statement",
    [
        "UPDATE inventory_snapshot SET sockets_added = '[]' WHERE false",
        "UPDATE inventory_snapshot SET added = '[]' WHERE false",
        "DELETE FROM inventory_snapshot WHERE false",
        "DELETE FROM os_info WHERE false",
        "TRUNCATE agent_process",
        "TRUNCATE agent_listen_socket",
        "ALTER TABLE agent_process ADD COLUMN x int",
    ],
)
def test_app_is_refused_everything_else(
    migrated_db: PgServer, app_conn: Conn, statement: str
) -> None:
    with rolled_back(app_conn) as conn:
        assert sqlstate(conn, statement) == "42501"


@pytest.mark.pg
def test_app_may_still_update_the_new_os_info_columns(
    migrated_db: PgServer, app_conn: Conn
) -> None:
    """TS §5.2 grants UPDATE on os_info as a whole; the ingest sets the four
    columns (REQ-297)."""
    with rolled_back(app_conn) as conn:
        assert (
            sqlstate(
                conn,
                "UPDATE os_info SET processes_reported_at = now(),"
                " sockets_reported_at = now(), processes_truncated = true,"
                " sockets_truncated = true WHERE false",
            )
            is None
        )


@pytest.mark.pg
def test_retention_reads_but_never_deletes_the_new_tables(
    migrated_db: PgServer, retention_conn: Conn
) -> None:
    """TS §5.3: no retention rule for agent_process or agent_listen_socket;
    the snapshot rule is unchanged."""
    with rolled_back(retention_conn) as conn:
        for table in NEW_TABLES:
            assert sqlstate(conn, f"SELECT count(*) FROM {table}") is None  # noqa: S608
            assert sqlstate(conn, f"DELETE FROM {table} WHERE false") == "42501"  # noqa: S608
            assert (
                sqlstate(conn, f"UPDATE {table} SET uid = uid WHERE false")  # noqa: S608
                == "42501"
            )
        assert sqlstate(conn, "DELETE FROM inventory_snapshot WHERE false") is None


@pytest.mark.pg
def test_new_table_acls_are_exactly_the_spec(migrated_db: PgServer) -> None:
    with migrated_db.connect("bitscan_migrate") as conn:
        rows = conn.execute(
            "SELECT table_name::text, grantee::text, privilege_type::text"
            " FROM information_schema.role_table_grants"
            " WHERE table_name = ANY(%s) AND grantee <> 'bitscan_owner'",
            (list(NEW_TABLES),),
        ).fetchall()
    got = {(t, g, p) for t, g, p in rows}
    expected = {
        (t, "bitscan_app", p)
        for t in NEW_TABLES
        for p in ("SELECT", "INSERT", "UPDATE", "DELETE")
    } | {(t, "bitscan_retention", "SELECT") for t in NEW_TABLES}
    assert got == expected


# ---------------------------------------------------------------- CHK-M12-109


@pytest.mark.pg
@pytest.mark.parametrize(
    ("statement", "values", "state"),
    [
        (SOCKET_INSERT, ("sctp", "10.0.0.1", 22, 0, None, 1), "23514"),
        (SOCKET_INSERT, ("tcp", "10.0.0.1", 65536, 0, None, 1), "23514"),
        (SOCKET_INSERT, ("tcp", "10.0.0.1", -1, 0, None, 1), "23514"),
        (SOCKET_INSERT, ("tcp", "not-an-ip", 22, 0, None, 1), "22P02"),
        (SOCKET_INSERT, ("tcp", "10.0.0.1", 22, 0, "u" * 65, 1), "22001"),
        (SOCKET_INSERT, ("tcp", "10.0.0.1", 22, None, None, 1), "23502"),
        (SOCKET_INSERT, ("tcp", "10.0.0.1", 22, 0, None, None), "23502"),
        (PROCESS_INSERT, (1, 0, 0, None, "c" * 17, T0, None), "22001"),
        (PROCESS_INSERT, (1, 0, 0, None, None, T0, None), "23502"),
        (PROCESS_INSERT, (1, 0, 0, None, "c", None, None), "23502"),
        (PROCESS_INSERT, (1, 0, 0, "u" * 65, "c", T0, None), "22001"),
        (PROCESS_INSERT, (1, 0, 0, None, "c", T0, "x" * 256), "22001"),
        (PROCESS_INSERT, (2**31, 0, 0, None, "c", T0, None), "22003"),
    ],
)
def test_constraints_refuse_out_of_column_values(
    migrated_db: PgServer,
    app_conn: Conn,
    statement: str,
    values: tuple[Any, ...],
    state: str,
) -> None:
    with rolled_back(app_conn) as conn:
        agent = insert_agent(conn)
        assert sqlstate(conn, statement, (agent, *values)) == state


@pytest.mark.pg
def test_maximal_values_fit_and_duplicates_and_cascade(
    migrated_db: PgServer, app_conn: Conn
) -> None:
    with rolled_back(app_conn) as conn:
        agent = insert_agent(conn)
        ok = (agent, "udp", "::", 65535, 4_294_967_295, "u" * 64, 2**63 - 1)
        assert sqlstate(conn, SOCKET_INSERT, ok) is None
        assert sqlstate(conn, SOCKET_INSERT, ok) == "23505"  # same primary key
        assert (
            sqlstate(conn, SOCKET_INSERT, (*ok[:6], 5)) is None
        )  # same key, other inode
        assert (
            sqlstate(conn, SOCKET_INSERT, (agent, "tcp", "127.0.0.1", 0, 0, None, 0))
            is None
        )
        proc = (
            agent,
            2**31 - 1,
            2**31 - 1,
            4_294_967_295,
            "u" * 64,
            "c" * 16,
            T0,
            "x" * 255,
        )
        assert sqlstate(conn, PROCESS_INSERT, proc) is None
        assert sqlstate(conn, PROCESS_INSERT, proc) == "23505"
        # agent_id ON DELETE CASCADE (TS §5.2): checked as the table owner,
        # since bitscan_app may not delete agents.
        counts = conn.execute(
            "SELECT (SELECT count(*) FROM agent_listen_socket WHERE agent_id = %(a)s),"
            " (SELECT count(*) FROM agent_process WHERE agent_id = %(a)s)",
            {"a": agent},
        ).fetchone()
        assert counts == (3, 1)


@pytest.mark.pg
def test_agent_delete_cascades_to_both_tables(
    migrated_db: PgServer, owner_conn: Conn
) -> None:
    with rolled_back(owner_conn) as conn:
        agent = insert_agent(conn)
        conn.execute(SOCKET_INSERT, (agent, "tcp", "10.0.0.1", 22, 0, None, 1))
        conn.execute(PROCESS_INSERT, (agent, 1, 0, 0, None, "c", T0, None))
        conn.execute("DELETE FROM agent WHERE agent_id = %s", (agent,))
        counts = conn.execute(
            "SELECT (SELECT count(*) FROM agent_listen_socket WHERE agent_id = %(a)s),"
            " (SELECT count(*) FROM agent_process WHERE agent_id = %(a)s)",
            {"a": agent},
        ).fetchone()
        assert counts == (0, 0)


# ------------------------------------------------ CHK-M12-108, -111, -112


SYSTEM_SCHEDULE = "SELECT row_to_json(s)::text FROM system_schedule s ORDER BY 1"
OLD_OS = (
    "SELECT md5(string_agg(row(agent_id, os_id, raw, collected_at)::text, '|'"
    " ORDER BY agent_id)) FROM os_info"
)
OLD_SNAP = (
    "SELECT md5(string_agg(row(snapshot_id, agent_id, list_sha256, package_count,"
    " added, removed, collected_at)::text, '|' ORDER BY snapshot_id))"
    " FROM inventory_snapshot"
)


@pytest.mark.pg
def test_upgrade_from_m0008_keeps_every_row_with_defaults(
    fresh_pg_server: PgServer, tmp_path: Path
) -> None:
    server = fresh_pg_server
    migrate_to(server, "m0008")
    with server.connect("bitscan_migrate") as conn:
        conn.execute("SET ROLE bitscan_owner")
        agents = [insert_agent(conn) for _ in range(3)]
        for i, agent in enumerate(agents):
            conn.execute(
                "INSERT INTO os_info (agent_id, os_id, raw, collected_at)"
                " VALUES (%s, 'ubuntu', %s, now())",
                (agent, f'{{"n": {i}}}'),
            )
            for j in range(2):
                conn.execute(
                    "INSERT INTO inventory_snapshot (agent_id, list_sha256,"
                    " package_count, added, removed, collected_at)"
                    " VALUES (%s, %s, %s, '[{\"name\": \"a\"}]', '[]', now())",
                    (agent, f"{i}{j}".ljust(64, "0"), 10 + j),
                )
        conn.commit()
        before = (
            conn.execute(OLD_OS).fetchone(),
            conn.execute(OLD_SNAP).fetchone(),
            conn.execute(SYSTEM_SCHEDULE).fetchall(),
            columns(conn, "system_schedule"),
        )
        assert conn.execute("SELECT count(*) FROM inventory_snapshot").fetchone() == (
            6,
        )

    # The real runner path to head: bitscan-manager db migrate (CHK-M12-111).
    dsn_file = write_dsn_file(tmp_path, "migrate_dsn", server.dsn("bitscan_migrate"))
    env = {"BITSCAN_MIGRATE_DSN_FILE": str(dsn_file)}
    proc = run_cli(["db", "migrate"], env)
    assert proc.returncode == 0, proc.stderr

    with server.connect("bitscan_migrate") as conn:
        after = (
            conn.execute(OLD_OS).fetchone(),
            conn.execute(OLD_SNAP).fetchone(),
            conn.execute(SYSTEM_SCHEDULE).fetchall(),
            columns(conn, "system_schedule"),
        )
        assert after == before  # REQ-293 (3), REQ-310 (3)
        assert conn.execute(
            "SELECT count(*), count(processes_reported_at), count(sockets_reported_at),"
            " bool_or(processes_truncated), bool_or(sockets_truncated) FROM os_info"
        ).fetchone() == (3, 0, 0, False, False)
        assert conn.execute(
            "SELECT count(*) FROM inventory_snapshot"
            " WHERE sockets_added = '[]'::jsonb AND sockets_removed = '[]'::jsonb"
        ).fetchone() == (6,)
        assert conn.execute("SELECT version_num FROM alembic_version").fetchone() == (
            "m0009",
        )
        owners = conn.execute(
            "SELECT tablename::text, tableowner::text FROM pg_tables"
            " WHERE tablename = ANY(%s) ORDER BY 1",
            (list(NEW_TABLES),),
        ).fetchall()
        assert owners == [(t, "bitscan_owner") for t in NEW_TABLES]

    # A second migrate is a no-op.
    proc = run_cli(["db", "migrate"], env)
    assert proc.returncode == 0, proc.stderr
    with server.connect("bitscan_migrate") as conn:
        assert conn.execute("SELECT version_num FROM alembic_version").fetchone() == (
            "m0009",
        )
        assert (conn.execute(OLD_OS).fetchone(), conn.execute(OLD_SNAP).fetchone()) == (
            before[0],
            before[1],
        )


# ---------------------------------------------------------------- CHK-M12-110


def _strings(path: Path) -> list[str]:
    """Every string constant outside the module docstring and the downgrade
    message: the SQL the migration can run."""
    tree = ast.parse(path.read_text(encoding="utf-8"))
    skip = {id(tree.body[0].value)} if isinstance(tree.body[0], ast.Expr) else set()
    for fn in tree.body:
        if isinstance(fn, ast.FunctionDef) and fn.name == "downgrade":
            skip |= {id(n) for n in ast.walk(fn)}
    return [
        n.value
        for n in ast.walk(tree)
        if isinstance(n, ast.Constant)
        and isinstance(n.value, str)
        and id(n) not in skip
        and n.value not in ("m0009", "m0008")
    ]


def test_revision_is_forward_only_after_m0008() -> None:
    tree = ast.parse(MIGRATION.read_text(encoding="utf-8"))
    values = {
        t.id: n.value.value
        for n in tree.body
        if isinstance(n, ast.AnnAssign | ast.Assign)
        and isinstance(n.value, ast.Constant)
        for t in (n.targets if isinstance(n, ast.Assign) else [n.target])
        if isinstance(t, ast.Name)
    }
    assert (values.get("revision"), values.get("down_revision")) == ("m0009", "m0008")
    (down,) = [
        n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == "downgrade"
    ]
    assert len(down.body) == 1 and isinstance(down.body[0], ast.Raise)


def test_migration_touches_only_the_spec_objects() -> None:
    """REQ-293: no other grant, table, index or data change; REQ-310 (3): no
    system_schedule change."""
    sql = "\n".join(
        s.split("--")[0] for t in _strings(MIGRATION) for s in t.split("\n")
    )
    upper = sql.upper()
    for word in (
        "DROP ",
        "REVOKE ",
        "INSERT ",
        "TRUNCATE ",
        "DELETE FROM",
        "SYSTEM_SCHEDULE",
    ):
        assert word not in upper, word
    stmts = [" ".join(s.split()) for s in sql.split(";") if s.strip()]
    grants = sorted(s for s in stmts if s.upper().startswith("GRANT"))
    assert grants == [
        "GRANT DELETE ON agent_process, agent_listen_socket TO bitscan_app",
        "GRANT UPDATE ON agent_process, agent_listen_socket TO bitscan_app",
    ]
    targets = set()
    pattern = re2.compile(
        r"(?i)^(?:ALTER TABLE|CREATE TABLE|CREATE INDEX \w+ ON)\s+(\w+)"
    )
    for s in stmts:
        if s.upper().startswith("GRANT"):
            continue
        m = pattern.search(s)
        assert m, s
        targets.add(m.group(1))
    assert targets == {"os_info", "inventory_snapshot", *NEW_TABLES}
