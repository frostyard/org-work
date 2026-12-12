# Plan: Org-work roadmap

Retrospective as of 2026-12-11. The phases group implemented behavior by
dependency, not release date. Checkmarks identify code and fixtures in this
repository, not production deployments, approvals or hosted settings.

## Phase 1

**Local tracker and operator visibility**

- [x] Capture the [workflow](../design/vision.md) in a [transactional tracker](../design/tracker.md) with explicit single and batch approval, dependency and capacity gates, review, operator evidence and manual steps.
- [x] Provide [board, history, CI wake and read-only dashboard](../specs/tracker.md) views of current work.
- **Done when:** a bad batch leaves no partial approval, two claims for the last slot produce one winner, and a restarted client can recover the winner and identify blocked dependents from the ledger. See [acceptance tests](../../acceptance/) and the [dashboard demo](../dashboard.md).

## Phase 2

**Integrated delivery evidence**

- [x] Add [head-bound reconciliation](../design/tracker.md) and [GitHub evidence rules](../specs/coordinator.md) for integrated steps, without an operator bypass.
- **Done when:** [interruption tests](../../internal/coordinator/reconcile_test.go) recover a remote PR or label without duplicating it, and the dependent stays blocked until merge and default-branch content are verified.

## Phase 3

**Managed workers and Unix transport**

- [x] Separate [selection and claim](../design/workers.md), persist worker identity, preserve legacy claims and expose [fixed roles and socket endpoints](../specs/workers.md).
- **Done when:** after restart a mismatched worker cannot claim or submit, the selected worker can recover, and a [broker session](../../cmd/org-work-broker/broker_test.go) runs only its configured backend arguments. See [managed acceptance cases](../../acceptance/managed_assignment_test.go).

## Phase 4

**Recoverable handoff notifications**

- [x] Implement [outstanding-work snapshots](../design/handoffs.md), [Pine notification and receipt rules](../specs/handoffs.md), receiver validation and separate bounded label reconciliation.
- **Done when:** the [temporary-ledger fixture](../../pine/ledger-handoff.test.mjs) rediscovers a pending review on restart, rejects a superseded SHA and leaves green work awaiting a human. [Source tests](../../pine/org-work-handoffs.test.ts) distinguish failed reads from empty scans.

## Repository adoption

- [x] Map the implementation into the [agent-ready repository](../design/agent-ready-repository.md), recording [decisions and contracts](../README.md) and the [maintainer checks](../new-repository.md).
- **Done when:** the documentation index resolves, design-to-ADR backlinks pass and a maintainer can locate each contract's tests without any host-specific runbook.

## Claim recovery

**Operator control of stopped, unsubmitted claims**

- [ADR-0008](../adr/0008-operator-claim-recovery.md) extends the [tracker](../design/tracker.md) and [worker](../design/workers.md) designs with [guarded transitions](../specs/tracker.md#claim-recovery) and [selection restrictions](../specs/workers.md#assignment-rules).
- **Done when:** a stale recovery cannot undo a submission, a park frees capacity without satisfying dependencies, a safety hold survives restart and cannot be released, and only a fresh eligible selection can claim released work. Verify on a disposable upgraded ledger, including denial of delayed writes by retired actors.

## Later / ideas

No additional phases are scheduled here. Host installation, scheduling,
checkout provisioning and operating policy are not tracker milestones.

## References

- Decisions: [ledger](../adr/0004-transactional-ledger.md), [delivery](../adr/0005-head-bound-evidence.md), [identities](../adr/0006-fixed-worker-identities.md), [handoffs](../adr/0007-snapshot-handoffs.md).
- Designs and specs: [tracker](../design/tracker.md) and [CLI](../specs/tracker.md), [coordinator](../specs/coordinator.md), [workers](../design/workers.md) and [MCP](../specs/workers.md), [handoffs](../design/handoffs.md) and [projection](../specs/handoffs.md).
