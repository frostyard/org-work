# Tracker and delivery evidence

Living document. The [vision](vision.md) describes the workflow. The [implementation map](../implementation-interfaces.md) links each component to its source.

## Overview

```text
operator CLI ─┐
role MCP ─────┼── ledger transactions ── SQLite ── board / history / ci-wake
              │                             └───── dashboard / hints
coordinator ──┘
     └──── GitHub API (outside the transaction)
```

The Go tracker stores a plan reference and an approved graph, not a checkout
or a copy of the referenced plan. The graph can cross repositories within a
plan. Its step identity is `(plan, key)`; dependencies use keys in that plan.

## Design

1. **Import.** The operator compares a pinned plan with its manifest. Parsing
   rejects invalid fields and checks the entire graph before taking the write
   lock. The ledger checks plan states and records revisions, queued steps and
   approval events in one transaction for the selection.
2. **Start.** A board snapshot derives blockers from all plans. The same gate
   logic runs again under the write lock. [Worker selection](workers.md) and
   claim are separate decisions. Only the claim puts a coder on the step.
3. **Review.** The coder submits a commit ID. Independent review binds to that
   ID. A replacement head invalidates prior review and CI progress without
   discarding the PR binding.
4. **Deliver.** An operator attests to ordinary steps. For integrated steps,
   the coordinator reads a snapshot, resolves the PR, verifies evidence for
   one stage, then submits the original snapshot with its observation. The
   ledger compares the current state, head, integration and PR before writing.
   A verified merge or manual verification can release dependencies. The final
   such transition also completes the plan.

`board` is a projection, not a work reservation. `history` explains decisions
but does not contain every configuration change. The dashboard reads policy,
board and recent events together. [Handoffs](handoffs.md) use a smaller query
and never consume rows.

## Recovering a managed claim

The [operator command](../specs/tracker.md#claim-recovery) compares the last
event ID for `(plan, key)` and checks eligibility under the same write lock
as assignment, claim and submission. An unrelated step can advance without
invalidating the decision. A competing submission either wins and prevents
recovery, or loses its binding and cannot commit. Recovery preserves the
approved graph and records the displaced assignment, retired identities and
operator decision separately from the current assignment.

The stored step returns to `queued` without a coder or provider. Readers
combine it with the recovery record: ordinary parks and immutable safety
holds appear as `parked` with blockers. Both free active and repository
branch capacity but neither satisfies a dependency or completes the plan.
Selection and claim must enforce the hold themselves, not depend on a host
filter. A release or reassignment request removes the dispatch block only;
[worker restrictions](workers.md) and normal gates still apply.

## Operational notes

Writers initialize the embedded [schema](../../internal/ledger/schema.sql) and
use SQLite immediate write transactions with a 15-second busy timeout. A
connection timeout is not proof of progress. Read the board and history before
retrying an uncertain operation. After an interrupted GitHub write, reconcile
the same step; do not infer failure from the missing local event. An unexpected
head, ambiguous PR or changed evidence needs investigation, not a manual
override of an integrated step.

For an existing file, CLI readers and the observer use a read-only connection.
They can bootstrap a missing or empty file, so verify the database path before
interpreting an empty board. The dashboard and hints command instead require
an existing file. The dashboard has no authentication; see [local viewing](../dashboard.md).

Do not infer dispatch eligibility from raw step rows. Follow the [recovery
upgrade and rollback precautions](../assignment-rollout.md#recovery-upgrade-and-rollback)
before upgrading an existing ledger.

## References

- Rationale: [ADR-0004](../adr/0004-transactional-ledger.md), [ADR-0005](../adr/0005-head-bound-evidence.md), [ADR-0008](../adr/0008-operator-claim-recovery.md).
- Contracts: [tracker](../specs/tracker.md), [coordinator](../specs/coordinator.md).
- Built in: [phase 1](../plans/roadmap.md#phase-1), [phase 2](../plans/roadmap.md#phase-2). See also [claim recovery](../plans/roadmap.md#claim-recovery).
