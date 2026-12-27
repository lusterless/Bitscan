# Agent records no manager key: wording for owner approval

Owner decision 2026-12-27 ("Agent does not save/record any keys", "I only want the cert for https"). Supersedes the agent half of the 2026-12-26 trust-on-first-use decision. The audit sink rule (TS §5.3) is unchanged. The code is on `feat/agent-no-recorded-key`; the owner approved the texts below on 2026-12-27 and they are applied, with the matching `ca_file` comment in TS §3.6.

## TS §3.2 Transport: replace the paragraph, the five rules and the closing paragraph

**Transport (owner decision 2026-12-27).** Agents connect over TLS 1.2+ (TLS 1.3 preferred). An agent needs only the manager's address and port. Agents have no certificates of their own, and plain HTTP is refused. The agent never stores the manager's certificate or key. It checks the manager on every connection, before it sends anything, by the first of these that applies:

1. **`ca_file` is set:** the certificate chain and host name must verify against that CA, and `manager_spki_sha256`, if set, must also match.
2. **`manager_spki_sha256` is set:** the SHA-256 of the manager's public key (leaf certificate, DER `SubjectPublicKeyInfo`) must match. Nothing else is checked.
3. **Neither is set (default):** any certificate is accepted. TLS encrypts the connection but does not prove who the manager is (§8.1). The agent logs a warning at start-up.

A refused connection is logged and retried with back-off. The manager's certificate and key can change at any time without a change on agents that use rule 3.

## Other TS lines

- §3.1 State row and §3.7 file table: remove `manager_key.sha256`.
- §8.1 "Tampered job in transit": the agent checks the manager by CA or configured key only when one is set. **Accepted risk (owner decision 2026-12-27)** when neither is set: whoever can intercept an agent's connection, at any time, can pose as the manager, capture its enrolment and agent tokens, and send that host jobs that run as root-equivalent.
- §8.3 Security row: "agent refuses a manager that fails its CA or configured key; without either it accepts any certificate and stores nothing".

## Project rules (same meaning)

- `.claude/CLAUDE.md`, owner decisions, "Agents need only the manager's address and port"
- `.claude/rules/security-invariants.md`, accepted risk "without `ca_file` or `manager_spki_sha256`"
- `.claude/rules/agent/agent.md`, "TLS", and any `manager_key.sha256` line there
