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
3. Compare board and history before resuming. Check that all consumers recognize `parked` and enforce retired actors and required successors. **Do not downgrade in place.** Older clients can mistake the stored `queued` row for runnable work or ignore recovery restrictions.
4. If the upgrade fails, keep dispatch stopped. Before any new decisions, rollback can restore the consistent pre-upgrade snapshot with its matching software. After any intervening writes, restoring it would lose events and may resurrect old claims. Preserve the current ledger, reconcile work and repair forward with recovery-aware software. Never roll back a safety hold to resume work.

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
