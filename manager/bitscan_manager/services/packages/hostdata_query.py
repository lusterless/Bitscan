"""Socket and process search parameters and CSV shapes (TS §7.5, §7.1, §6.3;
open question #160; TASK-266).

parse_socket_search and parse_process_search turn the raw query values into
a SocketQuery or ProcessQuery, or raise InvalidSearch naming the parameters,
never the values. Pure: no database, no regular expression. The host filters
(os, tag, host, agent_id) are parsed exactly as the package search does.
"""

import hashlib
import ipaddress
import json
import string
from collections.abc import Iterable, Mapping
from dataclasses import asdict, dataclass
from enum import StrEnum
from typing import Final
from uuid import UUID

from pydantic_core import to_jsonable_python

from bitscan_manager.services.packages.csv_export import write_csv
from bitscan_manager.services.packages.query import (
    MAX_LEN,
    Q_MIN,
    InvalidSearch,
    _agent_id,
    _os,
    _storable,
)
from bitscan_manager.services.packages.search import CSV_MAX_ROWS

__all__ = [
    "CSV_FILE_NAMES",
    "CSV_MAX_ROWS",
    "LOOPBACK_NETWORKS",
    "PROCESS_CSV_HEADERS",
    "PROCESS_MAX_LEN",
    "SOCKET_CSV_HEADERS",
    "SOCKET_MAX_LEN",
    "AddressMode",
    "HostFilter",
    "InvalidSearch",
    "ProcessFilter",
    "ProcessGroupBy",
    "ProcessQuery",
    "Protocol",
    "SocketFilter",
    "SocketGroupBy",
    "SocketQuery",
    "csv_document",
    "parse_process_search",
    "parse_socket_search",
]


class Protocol(StrEnum):
    TCP = "tcp"
    UDP = "udp"


class AddressMode(StrEnum):
    ANY = "any"  # #160 (a): no address filter, the default
    LOOPBACK = "loopback"
    NON_LOOPBACK = "non_loopback"  # #160 (b): wildcard binds included
    EXACT = "exact"  # not a parameter value; an address was given


class SocketGroupBy(StrEnum):
    PORT = "port"
    HOST = "host"


class ProcessGroupBy(StrEnum):
    NAME = "name"
    HOST = "host"


# #160 (b): what loopback matches; non_loopback is everything else.
LOOPBACK_NETWORKS: Final = ("127.0.0.0/8", "::1/128", "::ffff:127.0.0.0/104")
PORT_MAX: Final = 65_535
_HOST_LEN: Final = {k: MAX_LEN[k] for k in ("os", "tag", "host")}
# Characters, as the TS §5.2 columns count them (the #83 (h) rule); the
# longest IPv6 text form is 45 characters.
SOCKET_MAX_LEN: Final[Mapping[str, int]] = {
    "address": 45,
    "user": 64,
    **_HOST_LEN,
}
PROCESS_MAX_LEN: Final[Mapping[str, int]] = {
    "q": 16,
    "name": 16,
    "user": 64,
    "unit": 255,
    **_HOST_LEN,
}


@dataclass(frozen=True)
class HostFilter:
    os_id: str | None = None
    os_version_id: str | None = None
    tag: str | None = None
    host: str | None = None
    agent_id: UUID | None = None


@dataclass(frozen=True)
class SocketFilter:
    """port=N parses to port_from = port_to = N. address is the canonical
    text form when address_mode is EXACT, else None."""

    port_from: int | None = None
    port_to: int | None = None
    protocol: Protocol | None = None
    address_mode: AddressMode = AddressMode.ANY
    address: str | None = None
    user: str | None = None
    hosts: HostFilter = HostFilter()


@dataclass(frozen=True)
class ProcessFilter:
    q: str | None = None
    name: str | None = None
    user: str | None = None
    unit: str | None = None
    hosts: HostFilter = HostFilter()


def _scope(kind: str, shape: str, filt: SocketFilter | ProcessFilter) -> str:
    """Bound to the shape and every filter, in canonical form (lower-case
    UUID, enum values, ints): a cursor reused with any other filter or
    group_by is refused by decode_cursor."""
    text = json.dumps(
        asdict(filt),
        sort_keys=True,
        separators=(",", ":"),
        ensure_ascii=False,
        default=str,
    )
    digest = hashlib.sha256(text.encode("utf-8")).hexdigest()[:32]
    return f"{kind}:{shape}:{digest}"


@dataclass(frozen=True)
class SocketQuery:
    filter: SocketFilter
    group_by: SocketGroupBy | None

    def shape(self) -> str:
        return "rows" if self.group_by is None else self.group_by.value

    def cursor_scope(self) -> str:
        return _scope("sockets", self.shape(), self.filter)


@dataclass(frozen=True)
class ProcessQuery:
    filter: ProcessFilter
    group_by: ProcessGroupBy | None

    def shape(self) -> str:
        return "rows" if self.group_by is None else self.group_by.value

    def cursor_scope(self) -> str:
        return _scope("processes", self.shape(), self.filter)


def _check_lengths(params: Mapping[str, str | None], limits: Mapping[str, int]) -> None:
    for param, limit in limits.items():
        value = params.get(param)
        if value is not None and (
            value == "" or not _storable(value) or len(value) > limit
        ):
            raise InvalidSearch((param,))


def _hosts(params: Mapping[str, str | None]) -> HostFilter:
    raw_os, raw_agent = params.get("os"), params.get("agent_id")
    os_id, os_version_id = (None, None) if raw_os is None else _os(raw_os)
    return HostFilter(
        os_id=os_id,
        os_version_id=os_version_id,
        tag=params.get("tag"),
        host=params.get("host"),
        agent_id=None if raw_agent is None else _agent_id(raw_agent),
    )


def _port(param: str, value: str) -> int:
    """ASCII decimal digits only, 0-65,535 (#160 (e))."""
    if not (0 < len(value) <= 5 and all(c in string.digits for c in value)):
        raise InvalidSearch((param,))
    port = int(value)
    if port > PORT_MAX:
        raise InvalidSearch((param,))
    return port


def _address(value: str | None) -> tuple[AddressMode, str | None]:
    """A keyword, or one IPv4 or IPv6 address without a zone (an INET cast
    of a zone would fail in PostgreSQL)."""
    if value is None:
        return AddressMode.ANY, None
    if value in ("any", "loopback", "non_loopback"):
        return AddressMode(value), None
    if "%" in value:
        raise InvalidSearch(("address",))
    try:
        return AddressMode.EXACT, str(ipaddress.ip_address(value))
    except ValueError:
        raise InvalidSearch(("address",)) from None


def parse_socket_search(params: Mapping[str, str | None]) -> SocketQuery:
    """params: the raw values of the TS §7.5 socket names, None when absent.
    The first failing check raises."""
    get = params.get
    _check_lengths(params, SOCKET_MAX_LEN)
    raw_protocol, raw_group = get("protocol"), get("group_by")
    if raw_protocol is not None and raw_protocol not in tuple(Protocol):
        raise InvalidSearch(("protocol",))
    if raw_group is not None and raw_group not in tuple(SocketGroupBy):
        raise InvalidSearch(("group_by",))
    mode, address = _address(get("address"))

    raw_port, raw_from, raw_to = get("port"), get("port_from"), get("port_to")
    if raw_port is not None and (raw_from is not None or raw_to is not None):
        given = ("port", "port_from", "port_to")
        raise InvalidSearch(tuple(p for p in given if get(p) is not None))
    if (raw_from is None) != (raw_to is None):
        raise InvalidSearch(("port_from", "port_to"))
    port_from = port_to = None
    if raw_port is not None:
        port_from = port_to = _port("port", raw_port)
    elif raw_from is not None and raw_to is not None:
        port_from, port_to = _port("port_from", raw_from), _port("port_to", raw_to)
        if port_from > port_to:
            raise InvalidSearch(("port_from", "port_to"))

    return SocketQuery(
        filter=SocketFilter(
            port_from=port_from,
            port_to=port_to,
            protocol=None if raw_protocol is None else Protocol(raw_protocol),
            address_mode=mode,
            address=address,
            user=get("user"),
            hosts=_hosts(params),
        ),
        group_by=None if raw_group is None else SocketGroupBy(raw_group),
    )


def parse_process_search(params: Mapping[str, str | None]) -> ProcessQuery:
    """params: the raw values of the TS §7.5 process names, None when absent.
    The first failing check raises."""
    get = params.get
    _check_lengths(params, PROCESS_MAX_LEN)
    raw_group = get("group_by")
    if raw_group is not None and raw_group not in tuple(ProcessGroupBy):
        raise InvalidSearch(("group_by",))
    q, name = get("q"), get("name")
    if q is not None and len(q) < Q_MIN:
        raise InvalidSearch(("q",))
    if q is not None and name is not None:
        raise InvalidSearch(("name", "q"))

    return ProcessQuery(
        filter=ProcessFilter(
            q=q, name=name, user=get("user"), unit=get("unit"), hosts=_hosts(params)
        ),
        group_by=None if raw_group is None else ProcessGroupBy(raw_group),
    )


# ------------------------------------------------------- CSV (#160 (i), #84)

# The JSON keys of each shape in the TS §7.5 order (#160 (f), (i)).
SOCKET_CSV_HEADERS: Final[Mapping[str, tuple[str, ...]]] = {
    "rows": (
        "protocol",
        "address",
        "port",
        "user_name",
        "agent_id",
        "hostname",
        "last_seen_at",
    ),
    "port": ("protocol", "port", "host_count"),
    "host": ("agent_id", "hostname", "socket_count"),
}
PROCESS_CSV_HEADERS: Final[Mapping[str, tuple[str, ...]]] = {
    "rows": (
        "comm",
        "pid",
        "user_name",
        "systemd_unit",
        "started_at",
        "agent_id",
        "hostname",
    ),
    "name": ("comm", "host_count"),
    "host": ("agent_id", "hostname", "process_count"),
}
CSV_FILE_NAMES: Final[Mapping[str, str]] = {
    "sockets": "sockets.csv",
    "processes": "processes.csv",
}


def _cell(value: object) -> str:
    """The value as the JSON response writes it (UUIDs lower-case, instants
    ISO 8601); a null is an empty cell."""
    if value is None:
        return ""
    if isinstance(value, str):
        return value
    return str(to_jsonable_python(value))


def csv_document(header: tuple[str, ...], items: Iterable[object]) -> str:
    """The header record, then one record per item, reading the attribute
    named by each header key. Every cell, the header's too, goes through the
    shared escape_cell and RFC 4180 quoting with CRLF (TS §6.3)."""
    rows = ([_cell(getattr(item, key)) for key in header] for item in items)
    return write_csv(header, rows)
