# 0005 — Bind independent review and delivery evidence to the submitted head

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

A PR can keep its URL while its code changes. CI results, labels and merge
commits refer to different facts. A local transaction cannot include a GitHub
write or guarantee that a remote branch will not move.

## Decision

Require review of the current commit by a different actor and provider. A new
head returns unfinished work to review. Use operator observations for ordinary
steps and coordinator verification exclusively for integrated steps. Reconcile
one stage at a time, reading remote evidence outside the transaction and
checking the original step snapshot before committing. Leave merging to humans.

## Consequences

A retry can find a PR or label already written before a crash. A stale local
snapshot cannot advance a changed step. Remote writes are not rolled back by
a local conflict. Unprovable or ambiguous results can block progress even when
a PR looks green. The integration checks a specified file, not arbitrary
completion criteria or the quality of the implementation.

## Alternatives considered

- **Treat a label as completion:** neither the reviewed SHA nor merged content follows from a label.
- **Hold the write lock through GitHub calls:** stalls unrelated steps without making the two systems atomic.

## References

- Builds on: [ADR-0004](0004-transactional-ledger.md).
- Shapes: [vision](../design/vision.md), [tracker](../design/tracker.md), [tracker contract](../specs/tracker.md), [coordinator contract](../specs/coordinator.md), [roadmap](../plans/roadmap.md#phase-2).
