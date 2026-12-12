# Managed assignment rollout

Use this guide when an operator wants a named selection before every new code
claim. The [worker contract](specs/workers.md) also covers direct, unmanaged
stdio use. Nothing here selects a specific provider or configures a host.

## Prepare

1. Confirm all writers support assignments and retire older stdio processes before relying on enforcement. Check recovery against a disposable copy. A raw database writer or older binary is outside the policy boundary.
2. Prepare an operator-controlled roster using the [sample shape](../pine/implementers.json). Include only available implementers. Map each actor to its actual `provider/model`. Arrange independent reviewer access under a different actor and provider. A launch string is an assertion, not proof of the runtime model.
3. Choose direct, trusted MCP launches or the [Unix broker](../cmd/org-work-broker/README.md). If relying on sockets for separation, verify that each client can use only its own endpoint and cannot modify the ledger, executable or control files. The broker does not provide host isolation.
4. When ready, the operator runs `org-work --db DB require-assignments`. This is **database-wide and one-way through public interfaces**. Existing unselected claims retain their actor and provider. The command does not rewrite history or invent model provenance.

## Select and resume

Launch the orchestrator with `mcp --role orchestrator --actor dispatch --roster FILE`
after the global `--db DB` option. It exposes only `board` and
`assign_implementer`. The human must already have approved the pinned plan.

- Find an approved, queued code step without blockers. Inspect any existing `assignment` first. Select a listed actor with `assign_implementer(plan,key,implementer,reason)` **before** dispatch. An empty blockers array alone does not guarantee success: the actor may already be coding.
- A selection starts no work and reserves no capacity. After a restart reuse the recorded selection. A changed selection requires `replace:true` while still eligible and unclaimed. If the configured identity is unavailable, report that fact; do not silently substitute a provider.
- Give that implementer the approved revision, plan ID, key, repository and an authorized checkout. Its matching coder MCP must claim the step and submit the patch. A transport failure is not permission to run the operator CLI.
- For `review`, provide the current committed head and complete patch to the independent reviewer. Only the reviewer's own MCP records its verdict. A changed head requires fresh review. `ready-for-human` is a handoff, not completion or merge authority.

## Recovery upgrade and rollback

1. Pause dispatch, drain old clients and stop writers, including long-lived MCP and broker sessions. Take a consistent SQLite backup, including committed changes in the write-ahead log. Test restoration and migration on a private disposable copy first.
2. Upgrade writers, readers and dispatch consumers together. A recovery-aware writer initializes the additional schema when opening the ledger. Reading an existing file does not migrate it. Migration alone must not retire existing claims, invent assignments or enable mandatory assignment policy.
3. Compare board and history before resuming. Check that all consumers recognize `parked`, `assignment-held`, `ci-held`, `ci-rework` and `paused` and enforce retired actors and required successors. **Do not downgrade in place.** Older clients may dispatch a suspended assignment, process stale CI evidence or ignore recovery restrictions.
4. If the upgrade fails, keep dispatch stopped. Before any new decisions, rollback can restore the consistent pre-upgrade snapshot with its matching software. After any intervening writes, restoring it would lose events and may resurrect old claims. Preserve the current ledger, reconcile work and repair forward with recovery-aware software. Never roll back a safety hold to resume work.

## Pause and continue the same step

Use a [step pause](specs/tracker.md#step-pauses) to preserve the current phase,
worker binding and evidence during an interruption. An ordinary wait for a
worker or capacity needs no pause. Use `hold-ci` instead if CI rework must
require a new head, and `recover` for a stopped pre-submission claim whose
worker must be retired. Never substitute a pause for a safety hold.

1. Verify the task has stopped and cannot restart from a stale launch. Reconcile in-flight submissions, reviews and remote changes. Secure the checkout. The CLI does not stop a process, modify Git or cancel checks. A timeout is not proof of a stopped task.
2. Read `board` and `history PLAN`. Confirm an approved, managed, non-integrated code step. Match the latest event ID **for that step**, exact state and current submitted head (`-` only if `sha` is null). Use a non-sensitive reason visible to readers. The examples below are alternatives with illustrative bindings.

```sh
org-work --db DB board
org-work --db DB history 12
org-work --db DB pause 12 format 41 coding - 'Checkout unavailable; worker stopped'
# Or, for a submitted patch:
org-work --db DB pause 12 export 56 review aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa 'Review service unavailable'
```

The worker and active slot are free. A submitted head still occupies a branch
slot. Pauses do not complete work or unlock dependents. Before continuing,
verify the original identity, checkout, head and available capacity. A worker
may have taken another assignment during the pause; resolve any conflict
before restoring a coding step. Reread both views. Use the latest **`paused` event ID**, not the previous ID shown
in `pause.event`:

```sh
org-work --db DB history 12
org-work --db DB unpause 12 format 57 'Checkout restored and verified'
```

Reread the board and continue the restored phase only. Unpause does not
launch work or bypass review, CI or human merge. On a stale request or lost
response, reconcile board and history; never retry automatically with a
newer event ID. Neither action is available through MCP.

## Suspend or resume queue work

Use [queue holds](specs/tracker.md#queue-holds) only by explicit operator
choice. Verify on the host that the task stopped, cannot restart from an old
launch and has no submission in flight. Match the task, worker and session to
the step. A timeout, missing heartbeat or failed poll proves none of this.
Reconcile uncertain dispatch or delivery before acting; never launch a duplicate.
Do not edit the database or use these commands to lift a safety hold.

Read `board` and `history PLAN` before **each** command. Use the latest event
ID for the target step, not the plan. The examples use illustrative IDs and
bindings; replace them with the observed values. Keep reasons non-sensitive.

```sh
org-work --db DB board
org-work --db DB history 12
# Confirm cancellation and that the selection has not been claimed.
org-work --db DB hold-assignment 12 format 41 'Cancelled before claim; worker stopped'
# Later, after checking the host and rereading board and history:
org-work --db DB resume-held 12 format 43 'Worker available; old launch reconciled'
```

The selection survives. Other eligible work can use the worker while this
step is held. Resuming only restores queue eligibility under normal gates;
it does not launch a worker. For a stopped **claimed** task, see below.

For an unrelated upstream CI failure, verify the failing check against the
base and confirm the exact submitted head and PR. Optionally identify a
separate fix step (here `15 update-dependency`). The reference is not approval.

```sh
org-work --db DB history 12
org-work --db DB hold-ci 12 export 56 aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa \
  https://github.com/example/lib/pull/27 'Dependency check also fails on base' 15 update-dependency
# Later, after verifying the fix and rereading board and history:
org-work --db DB resume-held 12 export 58 'Base fixed; refresh the branch'
```

The PR still counts against the repository branch limit. The fix does not
release the hold. Resume marks the original coder busy in `ci-rework`, not
`ci`. The coder must submit a different head within scope and repeat review
and CI. Neither command authorizes a merge or bypasses delivery checks.

## Recover a stopped claim

Use [operator recovery](specs/tracker.md#claim-recovery) only after verifying
the previous worker has stopped and cannot resume from a stale launch. Check
for pending submissions and account for the branch, working tree and local
changes. If uncertain, stop here. The host owns checkout preservation and any
authorized handover; the command does not touch Git or stop a process.

- Read `board` and the latest event for this step in `history PLAN`. If either changes, reassess. Record a concise, non-sensitive reason; board and history are visible to other readers.
- For a safety refusal use `safety-hold`, not ordinary parking or routing to another worker. It cannot be lifted here. For an ordinary interruption, `park` keeps the step blocked without occupying capacity.
- After `release` or `reassign`, reread the board. The host's orchestrator must make a fresh roster-backed selection, honoring `recovery.retired` and any mandatory `recovery.preferred`. Then the selected worker must claim under normal gates. No event, operator request or stale dispatch is a claim.

See [ADR-0008](adr/0008-operator-claim-recovery.md), [worker design](design/workers.md), [handoffs](pine-integration-proposal.md)
and [delivery evidence](specs/coordinator.md) for the separate responsibilities.
