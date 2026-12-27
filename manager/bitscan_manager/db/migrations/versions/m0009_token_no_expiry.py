"""TS §3.2, §5.2 (owner decision 2026-12-27): an enrolment token may have no
expiry (expires_at NULL). It works until it is revoked or used up.
"""

from alembic import op

revision: str = "m0009"
down_revision: str | None = "m0008"
branch_labels: str | None = None
depends_on: str | None = None

STATEMENTS: tuple[str, ...] = (
    """
ALTER TABLE enrollment_token ALTER COLUMN expires_at DROP NOT NULL;
""",
)


def upgrade() -> None:
    for statement in STATEMENTS:
        op.execute(statement)


def downgrade() -> None:
    raise NotImplementedError("forward-only (TS §5.3)")
