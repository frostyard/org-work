# 0004 — Commit approved work and progress in one local ledger

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

A proposal may span repositories. An operator can accept the idea without
approving any particular implementation. Several agents can compete for the
last available slot, and any process may restart between actions.

## Decision

Use a local SQLite file shared by the Go entry points. Keep proposal,
acceptance and approval distinct. Only operator approval imports the pinned
revision and the entire dependency graph. Commit an explicit batch as a unit.
Check mutable preconditions, write the transition and append its audit event
in one transaction. Compute blockers from current rows, not from messages.

## Consequences

A fresh process can explain progress and recover unfinished work. A bad batch
member rolls back the whole selection. SQLite serializes writers; this assumes
a filesystem with reliable locking and a trusted owner of the file. Approval
validates the reference and manifest, not their semantic agreement. The
operator must compare them. Revised work needs a new plan.

## Alternatives considered

- **Use chat or a notification queue as the board:** delivery and restart order cannot arbitrate concurrent claims.
- **Import one step at a time:** a failed import could expose part of an unapproved graph.

## References

- Shapes: [vision](../design/vision.md), [tracker](../design/tracker.md), [tracker contract](../specs/tracker.md), [roadmap](../plans/roadmap.md#phase-1).
