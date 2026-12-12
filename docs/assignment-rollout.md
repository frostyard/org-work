# Managed assignment rollout

Use this guide when an operator wants a named selection before every new code
claim. The [worker contract](specs/workers.md) also covers direct, unmanaged
stdio use. Nothing here selects a specific provider or configures a host.

## Prepare

1. Confirm all writers support assignments and retire older stdio processes before relying on enforcement. Check recovery against a disposable copy. A raw database writer or older binary is outside the policy boundary.
2. Prepare an operator-controlled roster using the [sample shape](../pine/implementers.json). Include only available implementers. Map each actor to its actual `provider/model`. Arrange independent reviewer access under a different actor and provider. A launch string is an assertion, not proof of the runtime model.
3. Choose direct, trusted MCP launches or the [Unix broker](../cmd/org-work-broker/README.md). If relying on sockets for separation, verify that each client can use only its own endpoint and cannot modify the ledger, executable or control files. The broker does not provide host isolation.
4. When ready, the operator runs `org-work --db DB require-assignments`. This is **database-wide and one-way through public interfaces**. Existing unselected claims retain their actor and provider. The command does not rewrite history or invent model provenance.

## Select and recover

Launch the orchestrator with `mcp --role orchestrator --actor dispatch --roster FILE`
after the global `--db DB` option. It exposes only `board` and
`assign_implementer`. The human must already have approved the pinned plan.

- Find an approved, queued code step without blockers. Inspect any existing `assignment` first. Select a listed actor with `assign_implementer(plan,key,implementer,reason)` **before** dispatch. An empty blockers array alone does not guarantee success: the actor may already be coding.
- A selection starts no work and reserves no capacity. After a restart reuse the recorded selection. A changed selection requires `replace:true` while still eligible and unclaimed. If the configured identity is unavailable, report that fact; do not silently substitute a provider.
- Give that implementer the approved revision, plan ID, key, repository and an authorized checkout. Its matching coder MCP must claim the step and submit the patch. A transport failure is not permission to run the operator CLI.
- For `review`, provide the current committed head and complete patch to the independent reviewer. Only the reviewer's own MCP records its verdict. A changed head requires fresh review. `ready-for-human` is a handoff, not completion or merge authority.

See [worker design](design/workers.md), [handoffs](pine-integration-proposal.md)
and [delivery evidence](specs/coordinator.md) for the separate responsibilities.
