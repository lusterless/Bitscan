"""TASK-265: inventory members and heartbeat server_version in the agent-route
models (TP-M12-01; CHK-M12-050 to -053, -056 of tests/m12/test-plan.md).

The shared fixtures (tests/contract/fixtures, M12 entries) run through
test_contract_agent.py (model and JSON Schema) and the Go suite. This file
adds what fixtures cannot say: missing vs null per member (TS §6.5 L1416,
D3), the model-level item caps of TS §3.4 L247, and the exported schema of
the members.
"""

import copy
import json
from pathlib import Path
from typing import Any

import pytest
from pydantic import ValidationError

from bitscan_manager.api.agent import schemas
from tests.contract import loader

OPENAPI = Path(__file__).resolve().parents[1] / "openapi.json"
BASE = "inventory/request_valid_members_present.json"


def base() -> dict[str, Any]:
    (fx,) = [f for f in loader.fixtures() if f.file == BASE]
    body: dict[str, Any] = fx.body()
    return body


def body_with(socks: Any = ..., procs: Any = ...) -> dict[str, Any]:
    b = base()
    del b["listen_sockets"], b["processes"]
    if socks is not ...:
        b["listen_sockets"] = socks
    if procs is not ...:
        b["processes"] = procs
    return b


# ---------------------------------------------------------------- CHK-M12-052


@pytest.mark.parametrize("socks", ["missing", "null", "present"])
@pytest.mark.parametrize("procs", ["missing", "null", "present"])
def test_missing_null_and_present_are_kept_apart(socks: str, procs: str) -> None:
    full = base()
    value = {"missing": ..., "null": None}
    b = body_with(
        value.get(socks, full["listen_sockets"]), value.get(procs, full["processes"])
    )
    m = schemas.InventoryBody.model_validate_json(json.dumps(b))
    for name, state in (("listen_sockets", socks), ("processes", procs)):
        in_set = name in m.model_fields_set
        got = getattr(m, name)
        if state == "missing":
            assert not in_set and got is None
        elif state == "null":
            assert in_set and got is None
        else:
            assert (
                in_set
                and got is not None
                and len(got.items) == len(full[name]["items"])
            )


def test_missing_members_dump_like_the_0_6_0_body() -> None:
    """A body with no members (the N-1 shape) validates and its set fields are
    exactly the three 0.6.0 keys."""
    m = schemas.InventoryBody.model_validate_json(json.dumps(body_with()))
    assert m.model_fields_set == {"os_info", "packages", "list_sha256"}


# ---------------------------------------------------------------- CHK-M12-056


def _items(kind: str, n: int) -> list[dict[str, Any]]:
    b = base()
    tmpl = b[kind]["items"][0]
    out = []
    for i in range(n):
        item = copy.deepcopy(tmpl)
        if kind == "processes":
            item["pid"] = i + 1
        else:
            item["inode"] = i
        out.append(item)
    return out


@pytest.mark.parametrize(
    ("kind", "cap"), [("processes", 5_000), ("listen_sockets", 2_000)]
)
def test_item_caps_at_the_model(kind: str, cap: int) -> None:
    """TS §3.4 L247: at most 5,000 processes and 2,000 sockets, whatever
    truncated says (the audited 422 is TASK-271)."""
    for truncated in (False, True):
        ok = body_with(
            **{
                ("procs" if kind == "processes" else "socks"): {
                    "truncated": truncated,
                    "items": _items(kind, cap),
                }
            }
        )
        schemas.InventoryBody.model_validate_json(json.dumps(ok))
        over = body_with(
            **{
                ("procs" if kind == "processes" else "socks"): {
                    "truncated": truncated,
                    "items": _items(kind, cap + 1),
                }
            }
        )
        with pytest.raises(ValidationError):
            schemas.InventoryBody.model_validate_json(json.dumps(over))


# ------------------------------------------------------ CHK-M12-050, -053 doc


def test_openapi_member_and_item_schemas() -> None:
    doc = json.loads(OPENAPI.read_text(encoding="utf-8"))
    comps = doc["components"]["schemas"]

    def deref(node: dict[str, Any]) -> dict[str, Any]:
        while "$ref" in node:
            node = comps[node["$ref"].rsplit("/", 1)[1]]
        return node

    body = comps["InventoryBody"]
    for name, cap, item_keys in (
        (
            "listen_sockets",
            2_000,
            ["address", "inode", "port", "protocol", "uid", "user_name"],
        ),
        (
            "processes",
            5_000,
            ["comm", "pid", "ppid", "started_at", "systemd_unit", "uid", "user_name"],
        ),
    ):
        prop = body["properties"][name]
        variants = prop["anyOf"]
        assert {"type": "null"} in variants, prop
        (obj,) = [deref(v) for v in variants if v != {"type": "null"}]
        assert sorted(obj["properties"]) == ["items", "truncated"]
        assert sorted(obj["required"]) == ["items", "truncated"]
        assert obj["additionalProperties"] is False
        items = obj["properties"]["items"]
        assert items["maxItems"] == cap
        item = deref(items["items"])
        assert sorted(item["properties"]) == item_keys
        assert sorted(item["required"]) == item_keys  # nullable keys still present
        assert item["additionalProperties"] is False
    sock = deref(
        deref(
            [v for v in body["properties"]["listen_sockets"]["anyOf"] if "$ref" in v][0]
        )["properties"]["items"]["items"]
    )
    assert sock["properties"]["inode"]["maximum"] == 2**53 - 1  # lead 2026-12-10
    assert sock["properties"]["inode"]["minimum"] == 0
    assert sock["properties"]["uid"]["maximum"] == 4_294_967_295
    assert sock["properties"]["port"]["maximum"] == 65_535
    assert sock["properties"]["port"]["minimum"] == 0
    assert sock["properties"]["protocol"]["enum"] == ["tcp", "udp"]


def test_response_model_never_sends_null_server_version() -> None:
    """The exported schema has no null for server_version (#165 (a)); the
    route never sets it to null (CHK-M12-120). The Python model's own
    tolerance of null matches max_parallel_jobs (IMPL note) and is recorded,
    not asserted."""
    doc = json.loads(OPENAPI.read_text(encoding="utf-8"))
    sv = doc["components"]["schemas"]["HeartbeatResponse"]["properties"][
        "server_version"
    ]
    assert "anyOf" not in sv and sv["type"] == "string"
