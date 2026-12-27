# Enrolment tokens without expiry: approved wording

Owner decision 2026-12-27 ("add the no-expiry option"; allowed CIDRs "just like current design"). Status: approved and applied 2026-12-27 ("yes, apply the wording and open the 0.8.2 PR"). Migration `m0009`.

## `docs/spec/Technical_Specification.md`

Replace:

```text
| New agent, once at install | Default 24 h;
```

with:

```text
| New agent, once at install | Default 24 h, or no expiry;
```

## `docs/spec/Technical_Specification.md`

Replace:

```text
an expiry (default 24 h), optional `allowed_cidrs`, and `auto_approve` (default off).
```

with:

```text
an expiry (default 24 h, at most 720 h) or no expiry (owner decision 2026-12-27), optional `allowed_cidrs`, and `auto_approve` (default off). A token without expiry works until it is revoked or its uses run out; revoking it does not affect agents already enrolled.
```

## `docs/spec/Technical_Specification.md`

Replace:

```text
Creating a token with `auto_approve` or more than 100 uses alerts.
```

with:

```text
Creating a token with `auto_approve`, more than 100 uses or no expiry alerts.
```

## `docs/spec/Technical_Specification.md`

Replace:

```text
  expires_at    TIMESTAMPTZ NOT NULL,
  revoked_at    TIMESTAMPTZ,
  created_by    BIGINT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE enrollment_request
```

with:

```text
  expires_at    TIMESTAMPTZ,                -- NULL = no expiry (§3.2)
  revoked_at    TIMESTAMPTZ,
  created_by    BIGINT NOT NULL,
  created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE enrollment_request
```

## `docs/spec/Technical_Specification.md`

Replace:

```text
with reuse detection; results accepted only for the agent's own jobs; rate limits |
```

with:

```text
with reuse detection; results accepted only for the agent's own jobs; rate limits. **Accepted risk (owner decision 2026-12-27):** a stolen enrolment token without expiry can enrol fake hosts until it is revoked, without approval if it has `auto_approve` and from any address if it has no `allowed_cidrs`; such a host sends false data and receives the scan commands sent to it |
```

## `docs/spec/Technical_Specification.md`

Replace:

```text
enrolment token created with `auto_approve` or more than 100 uses;
```

with:

```text
enrolment token created with `auto_approve`, more than 100 uses or no expiry;
```

## `.claude/CLAUDE.md`

Replace:

```text
`max_uses` 1–10,000, a required expiry, optional
```

with:

```text
`max_uses` 1–10,000, an expiry or none (owner decision 2026-12-27), optional
```

## `.claude/rules/manager/enrolment-and-tokens.md`

Replace:

```text
a required expiry (default 24 h), optional
```

with:

```text
an expiry (default 24 h, at most 720 h) or none (owner decision 2026-12-27), optional
```

## `.claude/rules/manager/enrolment-and-tokens.md`

Replace:

```text
Creating a token with `auto_approve` or more than 100 uses alerts.
```

with:

```text
Creating a token with `auto_approve`, more than 100 uses or no expiry alerts.
```

## `.claude/rules/manager/audit-and-alerts.md`

Replace:

```text
enrolment token created with `auto_approve` or more than 100 uses;
```

with:

```text
enrolment token created with `auto_approve`, more than 100 uses or no expiry;
```
