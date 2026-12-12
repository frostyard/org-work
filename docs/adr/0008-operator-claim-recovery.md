# 0008 — Retire stalled claims by explicit operator decision

- **Status:** Accepted
- **Date:** 2026-12-11

## Context

An interrupted coder may resume under its recorded identity. If it cannot
continue, its claim still consumes capacity. Neither silence nor a lost reply
proves the worker stopped. A delayed submission can arrive after another
worker starts, and an old session has the same identity as a new session for
the same actor. A safety refusal is not a request to try another worker.

## Decision

Keep normal restart and pre-claim selection replacement unchanged. Give only
the operator CLI a separate recovery command for approved, managed code before
submission, excluding integrated work. The operator must first verify that
the worker has stopped and account for the checkout. Compare the latest event
for this step inside the write transaction. Retire the old actor for this
step, clear the live binding and record the previous selection, decision and
reason with an audit event.

An ordinary park frees capacity without making the step runnable. A safety
hold is immutable: there is no release, reassignment or other route back to
execution here. Release and targeted reassignment return eligible work to the
queue, not to a worker. Require a fresh roster-based selection and claim.
Neither recovery nor a notification changes human approval or proves delivery.

## Consequences

- A stale operator action cannot revoke a later claim. A retired actor cannot regain the step, even if this exhausts the roster.
- A parked step keeps its plan approved and dependents waiting indefinitely. Do not mark it done to clear the queue.
- The ledger cannot terminate a process, fence repository access or transfer files. The host must preserve checkout continuity and prevent concurrent edits.
- The stored step remains `queued`. Older software may miss holds and retired identities. Upgrade the whole access path; a binary downgrade alone is unsafe.

## Alternatives considered

- **Expire claims on timeout:** a quiet worker could still be writing, and a refusal could trigger an automatic retry.
- **Extend `replace:true` past claim:** confuses choosing a worker with revoking an active binding and provides no protection from delayed writes by a reused actor.
- **Reset submitted work:** discards the head against which review and delivery evidence must be checked.

## References

- Builds on: [ADR-0004](0004-transactional-ledger.md), [ADR-0005](0005-head-bound-evidence.md), [ADR-0006](0006-fixed-worker-identities.md).
- Shapes: [tracker design](../design/tracker.md), [worker design](../design/workers.md), [tracker contract](../specs/tracker.md#claim-recovery), [worker contract](../specs/workers.md), [roadmap](../plans/roadmap.md#claim-recovery).
- Operator guide: [upgrade and rollback](../assignment-rollout.md#recovery-upgrade-and-rollback).
