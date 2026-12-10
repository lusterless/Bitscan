"""TASK-265: the server_version gate, pure and service level (TP-M12-04).

Checks CHK-M12-060 to CHK-M12-062 of tests/m12/test-plan.md. Expected values:
TS §3.3 L207, §6.5 L1377 (server_version only for agents 0.7.0 or later),
#165 (a), (d) (Debian order through versions.compare; a version not starting
with a digit is older; 0.7.0~pre1-1 is older than 0.7.0), and dpkg itself
as the oracle for the order.
"""

import shutil
import subprocess

import pytest
import re2  # type: ignore[import-untyped]

from bitscan_manager import __version__
from bitscan_manager.services.agents import versions

from .test_fleet_services_unit import BeatWorld

OLDER = ["0.6.0-1", "0.6.9", "0.6.99-1", "0.7.0~pre1-1", "0.7.0~", "0.6.0", "0.1.0"]
NOT_A_VERSION = ["dev", "v0.7.0", "", "~0.7.0", "x0.8.0"]
NEWER = [
    "0.7.0",
    "0.7.0-1",
    "0.7.0+b1",
    "0.7.1",
    "0.8.0-1",
    "1.0.0",
    "10.0.0",
    "0.10.0",
]
PATTERN = re2.compile(r"^[0-9]+\.[0-9]+\.[0-9]+([.+~-][0-9A-Za-z.+~-]*)?$")


# ---------------------------------------------------------------- CHK-M12-060


def test_since_is_0_7_0() -> None:
    assert versions.SERVER_VERSION_SINCE == "0.7.0"


@pytest.mark.parametrize("version", OLDER + NOT_A_VERSION)
def test_older_and_non_numeric_agents_get_no_server_version(version: str) -> None:
    assert versions.sends_server_version(version) is False


@pytest.mark.parametrize("version", NEWER)
def test_agents_0_7_0_or_later_get_server_version(version: str) -> None:
    assert versions.sends_server_version(version) is True


@pytest.mark.skipif(shutil.which("dpkg") is None, reason="dpkg not installed")
@pytest.mark.parametrize("version", OLDER + NEWER)
def test_gate_agrees_with_dpkg(version: str) -> None:
    """The oracle: dpkg --compare-versions <v> ge 0.7.0."""
    ge = (
        subprocess.run(  # noqa: S603  # fixed argv, test-only values
            ["dpkg", "--compare-versions", version, "ge", "0.7.0"],  # noqa: S607
            check=False,
        ).returncode
        == 0
    )
    assert versions.sends_server_version(version) is ge


# ---------------------------------------------------------------- CHK-M12-061


@pytest.mark.parametrize(
    ("version", "sent"),
    [
        ("0.4.1-1", False),
        ("0.5.0~rc1-1", False),
        ("dev", False),
        ("0.5.0", True),
        ("0.6.0-1", True),
        ("0.7.0~pre1-1", True),
        ("1.0.0", True),
    ],
)
def test_parallel_jobs_gate_is_unchanged(version: str, sent: bool) -> None:
    assert versions.PARALLEL_JOBS_SINCE == "0.5.0"
    assert versions.sends_parallel_jobs(version) is sent


# ---------------------------------------------------------------- CHK-M12-062


def test_manager_version_matches_the_contract_pattern() -> None:
    assert PATTERN.search(__version__) and len(__version__) <= 32, __version__


# ----------------------------------------------------- service level (REQ-294)


@pytest.mark.parametrize("version", OLDER + NOT_A_VERSION[:2])
def test_service_answer_has_no_server_version_for_older_agents(version: str) -> None:
    assert BeatWorld().beat(version=version).server_version is None


@pytest.mark.parametrize("version", NEWER)
def test_service_answer_carries_the_manager_version(version: str) -> None:
    out = BeatWorld().beat(version=version)
    assert out.server_version == __version__
    assert out.max_parallel_jobs is not None  # 0.7.0 is past the 0.5.0 gate too
