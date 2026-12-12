# 0007 — Notify from outstanding work, not from event history

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

A host may miss a transition while offline or deliver a message after the
coder replaces the patch. The board includes more information than a wake
message needs. A notification receipt is not a review or a human decision.

## Decision

Project approved review and human-ready work with a dedicated read-only Go
command. Poll that projection from an optional Pine source. Keep bounded
receipts for outstanding hints, emit before checkpointing and periodically
repeat reminders. Match incoming payloads against a fresh projection. Keep
any GitHub label changes in a separate, explicitly invoked helper.

## Consequences

Review work can be found on restart without another transition. Duplicates
are possible and intermediate states can be missed. Invalid snapshots delay
notification; they must not clear receipts. Hosts must check current state
again at action time. The projection reduces message contents, not the access
of a process that can read the underlying ledger.

## Alternatives considered

- **Only report changes since the previous poll:** an unhandled but unchanged review can disappear indefinitely.
- **Send board rows:** exposes briefs and evidence to every event recipient.

## References

- Builds on: [ADR-0004](0004-transactional-ledger.md), [ADR-0005](0005-head-bound-evidence.md).
- Shapes: [handoff design](../design/handoffs.md), [handoff contract](../specs/handoffs.md), [roadmap](../plans/roadmap.md#phase-4).
