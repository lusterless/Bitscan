"""TASK-265: heartbeat server_version through the real route (TP-M12-04).

Checks CHK-M12-120 and CHK-M12-121 of tests/m12/test-plan.md (REQ-294 (1),
(3); TS §3.3 L207, §6.5 L1377; #165). Agents older than 0.7.0 must get no
server_version key at all (not null): the 0.6.0 Go decoder refuses an unknown
key and would drop the whole answer.
"""

from typing import Any

import pytest

from bitscan_manager import __version__
from bitscan_manager.api.agent import schemas

from . import test_heartbeat_api_pg as hb
from .test_heartbeat_api_pg import (
    KEYS,
    NEW_KEYS,
    OLD_KEYS,
    Env,
    ok,
    response_schema_errors,
)

env = hb.env
restore_settings = hb.restore_settings

pytestmark = pytest.mark.pg

ALLOWED = {
    "job_pull_seconds",
    "max_parallel_plugins",
    "max_parallel_jobs",
    "server_time",
    "server_version",
}


@pytest.mark.parametrize(
    ("version", "keys"),
    [
        ("0.4.1-1", OLD_KEYS),
        ("dev", OLD_KEYS),
        ("0.6.0-1", KEYS),
        ("0.6.9", KEYS),
        ("0.7.0~pre1-1", KEYS),
        ("0.7.0", NEW_KEYS),
        ("0.7.0-1", NEW_KEYS),
        ("0.8.0-1", NEW_KEYS),
    ],
)
def test_server_version_only_for_agents_0_7_0_or_later(
    env: Env, version: str, keys: list[str]
) -> None:
    a = env.agent()
    r = env.hb(a, env.body(agent_version=version))
    body: dict[str, Any] = ok(r)
    assert list(body) == keys, body
    assert ("server_version" in body) is (keys is NEW_KEYS)
    assert b'"server_version"' not in r.content or keys is NEW_KEYS  # never null
    if keys is NEW_KEYS:
        assert body["server_version"] == __version__
    # The answer satisfies the contract and the model (REQ-294 (2), (3)).
    assert set(body) <= ALLOWED
    assert not response_schema_errors(body)
    schemas.HeartbeatResponse.model_validate_json(r.content)


def test_the_gate_follows_the_version_of_each_heartbeat(env: Env) -> None:
    """An agent downgraded to 0.6.0 stops getting the key at once (rollback)."""
    a = env.agent()
    assert "server_version" in ok(env.hb(a, env.body(agent_version="0.7.0-1")))
    env.clock.at = env.clock.at.replace(minute=5)
    assert "server_version" not in ok(env.hb(a, env.body(agent_version="0.6.0-1")))


def test_no_job_or_command_key_in_any_answer(env: Env) -> None:
    a = env.agent()
    for v in ("0.6.0-1", "0.7.0", "9.9.9"):
        env.clock.at = env.clock.at.replace(second=(env.clock.at.second + 10) % 60)
        body = ok(env.hb(a, env.body(agent_version=v)))
        assert set(body) <= ALLOWED
        for word in ("jobs", "job_id", "command", "execute", "plugins", "processes"):
            assert word not in body
