# 0006 — Fix MCP identities at launch and persist implementer selection

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

An orchestrator can select a worker before that worker starts. A restart must
not silently route work to a different model. Giving the worker a database
path and an unrestricted command line would let it choose its own role.

## Decision

Bind each stdio server to a role and acting identity. Resolve implementers
through a launch-time roster and store the selection separately from a claim.
Support a persistent opt-in requirement for assignments. For Unix clients that
must not launch the backend directly, provide an optional broker with a fixed
backend command per listening socket.

## Consequences

Selection survives restart but reserves no capacity. Explicit replacement
ends at claim. Earlier unselected claims retain their original binding, not
invented model information. The operator must maintain consistent provider
names and restrict access to sockets and control files. A launch identity is
not runtime model attestation; a socket does not isolate same-user processes.

## Alternatives considered

- **Accept identity in tool arguments:** the caller could select its own privileges or impersonate a reviewer.
- **Dispatch first and remember the worker in chat:** a lost reply leaves no durable selection for recovery.

## References

- Builds on: [ADR-0004](0004-transactional-ledger.md), [ADR-0005](0005-head-bound-evidence.md).
- Shapes: [worker design](../design/workers.md), [worker contract](../specs/workers.md), [roadmap](../plans/roadmap.md#phase-3).
