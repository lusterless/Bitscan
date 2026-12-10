"""TASK-266: socket and process search parsing and CSV (TP-M12-06).

Checks CHK-M12-001 to CHK-M12-009 of tests/m12/test-plan.md. Expected values
come from TS §7.5 (L1465-L1471), §7.1, §6.3 (formula escaping), #160 (a)-(j)
and #84 (agreed 2026-12-10), not from the implementation. Every refusal names
parameters only, never values (REQ-038 (2)).
"""

import ast
import ipaddress
from dataclasses import dataclass
from datetime import UTC, datetime
from pathlib import Path
from uuid import UUID

import pytest

from bitscan_manager.api.pagination import decode_cursor, encode_cursor
from bitscan_manager.api.problems import Problem
from bitscan_manager.services.packages import hostdata_query as hq
from bitscan_manager.services.packages.hostdata_query import (
    CSV_FILE_NAMES,
    CSV_MAX_ROWS,
    LOOPBACK_NETWORKS,
    PROCESS_CSV_HEADERS,
    SOCKET_CSV_HEADERS,
    AddressMode,
    InvalidSearch,
    ProcessGroupBy,
    Protocol,
    SocketGroupBy,
    csv_document,
    parse_process_search,
    parse_socket_search,
)

MODULE = Path(hq.__file__)
AGENT = "1b4e28ba-2fa1-11d2-883f-0016d3cca427"
WILD4 = "0.0.0.0"  # noqa: S104  # an address value under test, never bound


def bad_socket(params: dict[str, str | None]) -> tuple[str, ...]:
    with pytest.raises(InvalidSearch) as err:
        parse_socket_search(params)
    return err.value.params


def bad_process(params: dict[str, str | None]) -> tuple[str, ...]:
    with pytest.raises(InvalidSearch) as err:
        parse_process_search(params)
    return err.value.params


# ---------------------------------------------------------------- CHK-M12-001


def test_socket_empty_params_is_whole_fleet_rows() -> None:
    q = parse_socket_search({})
    f = q.filter
    assert (f.port_from, f.port_to, f.protocol, f.user) == (None, None, None, None)
    assert f.address_mode is AddressMode.ANY and f.address is None  # #160 (a)
    assert q.group_by is None and q.shape() == "rows"


@pytest.mark.parametrize("port", ["0", "22", "65535", "00080"])
def test_socket_exact_port_is_inclusive_single_range(port: str) -> None:
    f = parse_socket_search({"port": port}).filter
    assert f.port_from == f.port_to == int(port)


@pytest.mark.parametrize(("lo", "hi"), [("1", "1024"), ("0", "65535"), ("443", "443")])
def test_socket_port_range(lo: str, hi: str) -> None:
    f = parse_socket_search({"port_from": lo, "port_to": hi}).filter
    assert (f.port_from, f.port_to) == (int(lo), int(hi))


@pytest.mark.parametrize("proto", ["tcp", "udp"])
def test_socket_protocol(proto: str) -> None:
    assert parse_socket_search({"protocol": proto}).filter.protocol == Protocol(proto)


@pytest.mark.parametrize(
    ("raw", "mode"),
    [
        ("any", AddressMode.ANY),
        ("loopback", AddressMode.LOOPBACK),
        ("non_loopback", AddressMode.NON_LOOPBACK),
    ],
)
def test_socket_address_modes(raw: str, mode: AddressMode) -> None:
    f = parse_socket_search({"address": raw}).filter
    assert f.address_mode is mode and f.address is None


@pytest.mark.parametrize(
    "raw", [WILD4, "::", "192.0.2.1", "2001:db8::1", "2001:DB8::1", "::1"]
)
def test_socket_exact_address_same_inet_value(raw: str) -> None:
    f = parse_socket_search({"address": raw}).filter
    assert f.address_mode is AddressMode.EXACT
    assert f.address is not None
    assert ipaddress.ip_address(f.address) == ipaddress.ip_address(raw)


def test_socket_user_and_host_filters() -> None:
    f = parse_socket_search(
        {
            "user": "www-data",
            "os": "ubuntu:24.04",
            "tag": "web",
            "host": "web-0",
            "agent_id": AGENT.upper(),
        }
    ).filter
    assert f.user == "www-data"
    assert (f.hosts.os_id, f.hosts.os_version_id) == ("ubuntu", "24.04")
    assert (f.hosts.tag, f.hosts.host) == ("web", "web-0")
    assert f.hosts.agent_id == UUID(AGENT)
    assert parse_socket_search({"os": "ubuntu"}).filter.hosts.os_version_id is None


@pytest.mark.parametrize("group", ["port", "host"])
def test_socket_group_by(group: str) -> None:
    q = parse_socket_search({"group_by": group})
    assert q.group_by is SocketGroupBy(group) and q.shape() == group


# ---------------------------------------------------------------- CHK-M12-002


@pytest.mark.parametrize(
    ("params", "names"),
    [
        ({"port": "65536"}, ("port",)),
        ({"port": "-1"}, ("port",)),
        ({"port": "abc"}, ("port",)),
        ({"port": "+22"}, ("port",)),
        ({"port": " 22"}, ("port",)),
        ({"port": "1e3"}, ("port",)),
        ({"port": "٢٢"}, ("port",)),  # non-ASCII digits
        ({"port": "000080"}, ("port",)),
        ({"port": ""}, ("port",)),
        ({"port_from": "10"}, ("port_from", "port_to")),
        ({"port_to": "10"}, ("port_from", "port_to")),
        ({"port_from": "20", "port_to": "10"}, ("port_from", "port_to")),
        ({"port_from": "0", "port_to": "65536"}, ("port_to",)),
        ({"port_from": "x", "port_to": "10"}, ("port_from",)),
        (
            {"port": "22", "port_from": "1", "port_to": "2"},
            ("port", "port_from", "port_to"),
        ),
        ({"port": "22", "port_from": "1"}, ("port", "port_from")),
        ({"port": "22", "port_to": "1"}, ("port", "port_to")),
        ({"protocol": "sctp"}, ("protocol",)),
        ({"protocol": "TCP"}, ("protocol",)),
        ({"protocol": ""}, ("protocol",)),
        ({"address": "localhost"}, ("address",)),
        ({"address": "10.0.0.0/8"}, ("address",)),
        ({"address": "fe80::1%eth0"}, ("address",)),
        ({"address": "256.0.0.1"}, ("address",)),
        ({"address": ""}, ("address",)),
        ({"address": "Loopback"}, ("address",)),
        ({"group_by": "user"}, ("group_by",)),
        ({"group_by": "name"}, ("group_by",)),
        ({"group_by": ""}, ("group_by",)),
        ({"user": ""}, ("user",)),
        ({"user": "u" * 65}, ("user",)),
        ({"user": "a\x00b"}, ("user",)),
        ({"agent_id": "not-a-uuid"}, ("agent_id",)),
        ({"agent_id": AGENT.replace("-", "")}, ("agent_id",)),
        ({"os": ":24.04"}, ("os",)),
        ({"host": ""}, ("host",)),
        ({"tag": "t" * 65}, ("tag",)),
    ],
)
def test_socket_400_rules(
    params: dict[str, str | None], names: tuple[str, ...]
) -> None:
    assert bad_socket(params) == tuple(sorted(names))


def test_socket_refusal_names_parameter_never_value() -> None:
    marker = "zz-MARKER-zz"
    with pytest.raises(InvalidSearch) as err:
        parse_socket_search({"address": marker})
    assert marker not in str(err.value) and marker not in repr(err.value.args)


def test_user_64_characters_is_accepted() -> None:
    assert parse_socket_search({"user": "u" * 64}).filter.user == "u" * 64


# ---------------------------------------------------------------- CHK-M12-003


def test_process_params_parse() -> None:
    q = parse_process_search(
        {"q": "ngi", "user": "root", "unit": "nginx.service", "tag": "web"}
    )
    f = q.filter
    assert (f.q, f.name, f.user, f.unit, f.hosts.tag) == (
        "ngi",
        None,
        "root",
        "nginx.service",
        "web",
    )
    assert q.group_by is None and q.shape() == "rows"
    assert parse_process_search({"name": "nginx"}).filter.name == "nginx"


@pytest.mark.parametrize("group", ["name", "host"])
def test_process_group_by(group: str) -> None:
    q = parse_process_search({"group_by": group})
    assert q.group_by is ProcessGroupBy(group) and q.shape() == group


def test_process_column_bounds_accepted() -> None:
    # comm is VARCHAR(16), systemd_unit VARCHAR(255) (TS §5.2); #83 (h) rule.
    f = parse_process_search(
        {"q": "c" * 16, "user": "u" * 64, "unit": "x" * 255}
    ).filter
    assert (len(f.q or ""), len(f.user or ""), len(f.unit or "")) == (16, 64, 255)
    assert parse_process_search({"name": "n" * 16}).filter.name == "n" * 16


# ---------------------------------------------------------------- CHK-M12-004


@pytest.mark.parametrize(
    ("params", "names"),
    [
        ({"q": "ngi", "name": "nginx"}, ("name", "q")),
        ({"q": ""}, ("q",)),
        ({"q": "n"}, ("q",)),
        ({"q": "ng"}, ("q",)),
        ({"group_by": "port"}, ("group_by",)),
        ({"group_by": "NAME"}, ("group_by",)),
        ({"name": ""}, ("name",)),
        ({"unit": ""}, ("unit",)),
        ({"unit": "x" * 256}, ("unit",)),
        ({"user": "u" * 65}, ("user",)),
        ({"q": "ab\x00"}, ("q",)),
        ({"agent_id": "nope"}, ("agent_id",)),
        # Over the comm column (16): the #83 (h) column-length rule.
        ({"q": "c" * 17}, ("q",)),
        ({"name": "n" * 17}, ("name",)),
    ],
)
def test_process_400_rules(
    params: dict[str, str | None], names: tuple[str, ...]
) -> None:
    assert bad_process(params) == tuple(sorted(names))


def test_process_q_three_characters_is_minimum() -> None:
    assert parse_process_search({"q": "ngi"}).filter.q == "ngi"


# ---------------------------------------------------------------- CHK-M12-005


def test_cursor_scope_accepts_same_filters() -> None:
    a = parse_socket_search({"port": "22", "agent_id": AGENT})
    b = parse_socket_search({"port": "22", "agent_id": AGENT.upper()})
    assert a.cursor_scope() == b.cursor_scope()
    cur = encode_cursor(a.cursor_scope(), [22, "tcp"])
    assert decode_cursor(b.cursor_scope(), cur) == [22, "tcp"]


@pytest.mark.parametrize(
    "other",
    [
        {"port": "23"},
        {"port": "22", "protocol": "tcp"},
        {"port": "22", "address": "loopback"},
        {"port": "22", "user": "root"},
        {"port": "22", "tag": "x"},
        {"port": "22", "group_by": "port"},
        {"port": "22", "group_by": "host"},
        {"port_from": "22", "port_to": "23"},
    ],
)
def test_cursor_scope_refuses_other_socket_filters(other: dict[str, str]) -> None:
    base = parse_socket_search({"port": "22"})
    cur = encode_cursor(base.cursor_scope(), [22])
    with pytest.raises(Problem) as err:
        decode_cursor(parse_socket_search(other).cursor_scope(), cur)
    assert err.value.status == 400


def test_cursor_scope_sockets_vs_processes_and_group_shapes_differ() -> None:
    scopes = {
        parse_socket_search({}).cursor_scope(),
        parse_socket_search({"group_by": "port"}).cursor_scope(),
        parse_socket_search({"group_by": "host"}).cursor_scope(),
        parse_process_search({}).cursor_scope(),
        parse_process_search({"group_by": "name"}).cursor_scope(),
        parse_process_search({"group_by": "host"}).cursor_scope(),
    }
    assert len(scopes) == 6


@pytest.mark.parametrize(
    "other",
    [
        {"q": "ngj"},
        {"name": "ngi"},
        {"q": "ngi", "user": "x"},
        {"q": "ngi", "unit": "u"},
    ],
)
def test_cursor_scope_refuses_other_process_filters(other: dict[str, str]) -> None:
    base = parse_process_search({"q": "ngi"})
    cur = encode_cursor(base.cursor_scope(), ["ngi"])
    with pytest.raises(Problem) as err:
        decode_cursor(parse_process_search(other).cursor_scope(), cur)
    assert err.value.status == 400


def test_tampered_cursor_refused() -> None:
    scope = parse_socket_search({}).cursor_scope()
    cur = encode_cursor(scope, [22, "tcp"])
    flipped = cur[:-2] + ("A" if cur[-2] != "A" else "B") + cur[-1]
    with pytest.raises(Problem) as err:
        decode_cursor(scope, flipped)
    assert err.value.status == 400


# ---------------------------------------------------------------- CHK-M12-006


@pytest.mark.parametrize(
    ("addr", "loop"),
    [
        ("127.0.0.1", True),
        ("127.255.255.254", True),
        ("::1", True),
        ("::ffff:127.0.0.1", True),
        (WILD4, False),
        ("::", False),
        ("128.0.0.1", False),
        ("::2", False),
        ("::ffff:10.0.0.1", False),
        ("126.255.255.255", False),
    ],
)
def test_loopback_networks_160b(addr: str, loop: bool) -> None:
    ip = ipaddress.ip_address(addr)
    nets = [ipaddress.ip_network(n) for n in LOOPBACK_NETWORKS]
    hit = any(ip.version == n.version and ip in n for n in nets)
    assert hit is loop
    assert set(nets) == {
        ipaddress.ip_network("127.0.0.0/8"),
        ipaddress.ip_network("::1/128"),
        ipaddress.ip_network("::ffff:127.0.0.0/104"),
    }


# ---------------------------------------------------------------- CHK-M12-007


def test_csv_headers_are_ts_7_5_row_keys_in_order() -> None:
    assert SOCKET_CSV_HEADERS["rows"] == (
        "protocol",
        "address",
        "port",
        "user_name",
        "agent_id",
        "hostname",
        "last_seen_at",
    )
    assert PROCESS_CSV_HEADERS["rows"] == (
        "comm",
        "pid",
        "user_name",
        "systemd_unit",
        "started_at",
        "agent_id",
        "hostname",
    )
    # #160 (f) group row shapes.
    assert SOCKET_CSV_HEADERS["port"] == ("protocol", "port", "host_count")
    assert SOCKET_CSV_HEADERS["host"] == ("agent_id", "hostname", "socket_count")
    assert PROCESS_CSV_HEADERS["name"] == ("comm", "host_count")
    assert PROCESS_CSV_HEADERS["host"] == ("agent_id", "hostname", "process_count")
    assert dict(CSV_FILE_NAMES) == {
        "sockets": "sockets.csv",
        "processes": "processes.csv",
    }


# ---------------------------------------------------------------- CHK-M12-008


@dataclass
class SockRow:
    protocol: str
    address: str
    port: int
    user_name: str | None
    agent_id: UUID
    hostname: str
    last_seen_at: datetime


@dataclass
class ProcRow:
    comm: str
    pid: int
    user_name: str | None
    systemd_unit: str | None
    started_at: datetime
    agent_id: UUID
    hostname: str


TRIGGERS = ["=1+1", "+1", "-x", "@sum", "\tx", "\rx", " =x", "\t+x", "  @x"]
T0 = datetime(2026, 12, 10, 0, 0, tzinfo=UTC)


def _records(doc: str) -> list[str]:
    assert doc.endswith("\r\n")
    return doc[:-2].split("\r\n")


def test_process_csv_planted_cells() -> None:
    row = ProcRow("=cmd|x", 42, None, "-x.service", T0, UUID(AGENT), "h1")
    doc = csv_document(PROCESS_CSV_HEADERS["rows"], [row])
    head, line = _records(doc)
    assert head == "comm,pid,user_name,systemd_unit,started_at,agent_id,hostname"
    assert line == f"'=cmd|x,42,,'-x.service,2026-12-10T00:00:00Z,{AGENT},h1"


@pytest.mark.parametrize("cell", TRIGGERS)
@pytest.mark.parametrize("col", ["comm", "user_name", "systemd_unit", "hostname"])
def test_process_csv_every_text_column_escaped(cell: str, col: str) -> None:
    values = {
        "comm": "c",
        "pid": 1,
        "user_name": "u",
        "systemd_unit": "s",
        "started_at": T0,
        "agent_id": UUID(AGENT),
        "hostname": "h",
    }
    values[col] = cell
    doc = csv_document(PROCESS_CSV_HEADERS["rows"], [ProcRow(**values)])  # type: ignore[arg-type]
    body = doc.split("\r\n", 1)[1]
    expected = "'" + cell
    if "\r" in expected:
        expected = '"' + expected + '"'
    assert ("," + expected) in ("," + body)


@pytest.mark.parametrize("cell", TRIGGERS)
@pytest.mark.parametrize("col", ["protocol", "address", "user_name", "hostname"])
def test_socket_csv_every_text_column_escaped(cell: str, col: str) -> None:
    values = {
        "protocol": "tcp",
        "address": WILD4,
        "port": 22,
        "user_name": "root",
        "agent_id": UUID(AGENT),
        "hostname": "h",
        "last_seen_at": T0,
    }
    values[col] = cell
    doc = csv_document(SOCKET_CSV_HEADERS["rows"], [SockRow(**values)])  # type: ignore[arg-type]
    body = doc.split("\r\n", 1)[1]
    expected = "'" + cell
    if "\r" in expected:
        expected = '"' + expected + '"'
    assert ("," + expected) in ("," + body)
    # The raw trigger never starts a cell.
    assert ("," + cell) not in ("," + body).replace("," + expected, "")


def test_group_csv_cells_escaped() -> None:
    @dataclass
    class NameGroup:
        comm: str
        host_count: int

    doc = csv_document(PROCESS_CSV_HEADERS["name"], [NameGroup("@evil", 3)])
    assert _records(doc) == ["comm,host_count", "'@evil,3"]


def test_csv_plain_cells_unchanged_and_rfc4180_quoting() -> None:
    row = SockRow("tcp", "::", 22, 'a,"b"', UUID(AGENT), "x\ny", T0)
    doc = csv_document(SOCKET_CSV_HEADERS["rows"], [row])
    assert doc.split("\r\n", 1)[1] == (
        f'tcp,::,22,"a,""b""",{AGENT},"x\ny",2026-12-10T00:00:00Z\r\n'
    )
    assert not doc.startswith("﻿")


def test_csv_header_cell_goes_through_escape() -> None:
    doc = csv_document(("-h", "ok"), [])
    assert doc == "'-h,ok\r\n"


def test_csv_null_is_empty_cell() -> None:
    row = ProcRow("c", 1, None, None, T0, UUID(AGENT), "h")
    line = _records(csv_document(PROCESS_CSV_HEADERS["rows"], [row]))[1]
    assert line == f"c,1,,,2026-12-10T00:00:00Z,{AGENT},h"


# ---------------------------------------------------------------- CHK-M12-009


def test_csv_cap_is_100000() -> None:
    assert CSV_MAX_ROWS == 100_000


# ------------------------------------------------------------ static (G1, S)


def test_module_is_pure_no_re_no_sql_no_db() -> None:
    tree = ast.parse(MODULE.read_text(encoding="utf-8"))
    mods: set[str] = set()
    for node in ast.walk(tree):
        if isinstance(node, ast.Import):
            mods.update(a.name for a in node.names)
        elif isinstance(node, ast.ImportFrom) and node.module:
            mods.add(node.module)
    assert "re" not in mods
    assert not any(
        m.startswith(("bitscan_manager.repositories", "sqlalchemy", "psycopg"))
        for m in mods
    )
