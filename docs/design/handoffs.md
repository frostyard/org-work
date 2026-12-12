# Outstanding work and Pine handoffs

Living document. Pine is an optional host. The [tracker](tracker.md) works without it.

## Overview

```text
SQLite ── org-work-hints ── JSON snapshot ── Pine source ── hint
                                                ↕            ↓
                                          host receipts   receiver
                                                             ↓
                                                 fresh hint comparison
```

The CLI's `ci-wake`, the coordinator's `due_work` and the Pine source answer
different questions. The first lists all CI work, the second lists integrated
steps eligible for reconciliation, and the third signals a pending review or
human handoff. None dequeues work.

## Design

The [Go projector](../../cmd/org-work-hints/main.go) joins plans and current
steps in one read. It omits briefs, notes, credentials and artifact contents.
The [source](../../pine/org-work-handoffs.ts) runs the configured reader,
validates the whole result, emits new or due hints and checkpoints only the
outstanding set in host key-value storage. Receipts record notifications, not
acknowledgments that a reviewer or operator did anything.

The [receiver](../../pine/receiver.py) compares a payload with another read.
A match is a reason to inspect the current board, not a delegation or a
review. A head can still change after the comparison. The reviewer must
submit the exact head through its own MCP. GitHub label reconciliation, where
used, is a separate operation with different permissions; it is not part of
polling or payload verification.

## Operational notes

A failed poll must not look like zero outstanding work. Check the source's
status, the configured paths and the reader's exit status. A restart repeats
pending review hints, but does not unconditionally repeat an unchanged human
reminder. A failure between emission and checkpoint can duplicate a message.
After missed or batched events, inspect the outstanding rows directly. A
snapshot cannot reconstruct every intermediate transition.

The repository contains adapters and tests, not an installed subscription,
worker fleet, schedule or grant of GitHub authority. See the [integration scope](../pine-integration-proposal.md).

## References

- Rationale: [ADR-0007](../adr/0007-snapshot-handoffs.md).
- Contract: [handoff projection, delivery and receipt](../specs/handoffs.md).
- Built in: [phase 4](../plans/roadmap.md#phase-4).
