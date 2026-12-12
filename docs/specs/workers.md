# Spec: MCP roles, managed assignments and Unix broker

This contract covers direct stdio launches and the optional socket relay. The
operator CLI is separate from the MCP role named `owner`.

## Interface

`org-work --db PATH mcp --role ROLE --actor NAME [--provider NAME] [--model PROVIDER/MODEL] [--roster FILE]`

Role and actor default to `observer`. Other roles require their own actor.
Coder and reviewer require a provider. A supplied model must match its provider.
Only the orchestrator takes a roster, and it must have one. Every role exposes
`board()` and **only** the following additional tools:

| Role | Tools | Successful text content |
| --- | --- | --- |
| `observer` | None | Board JSON only |
| `owner` | `propose(title,evidence)` | Integer ID as JSON |
| `orchestrator` | `assign_implementer(plan,key,implementer,reason[,replace])` | `Recorded` |
| `coder` | `claim(plan,key)`, `submit_patch(plan,key,sha)` | Claim row JSON, `Recorded` respectively |
| `reviewer` | `review(plan,key,sha,passed,notes)` | `Recorded` |
| `coordinator` | `due_work()`, `reconcile_step(plan,key)` | [Coordinator JSON](coordinator.md) |

`plan` is a positive integer; `passed` and optional `replace` are booleans;
other arguments are strings. Targets and heads use the [tracker formats](tracker.md).
Invalid calls, including added identity parameters, must fail. A claim row
has the step's stored fields with `deps` as JSON **text** and no `assignment`,
`integration` or `blockers`. A board step instead has an array for `deps`.

## Assignment rules

1. The roster is a nonempty JSON object in a regular file of at most 64 KiB. Keys match `implementer-[a-z0-9][a-z0-9_-]{0,18}`; reject duplicates. Values match `[a-z0-9][a-z0-9_-]*/[A-Za-z0-9][A-Za-z0-9._:/-]*` and are at most 256 bytes. The first segment is the provider. See the [sample roster](../../pine/implementers.json).
2. Selection requires a listed implementer, nonblank reason, approved queued code step, no dependency or capacity blocker, and an actor not already coding. Record `assignment` with `actor,provider,model,reason,assigned_by` and an `assigned` event. The step remains queued. With gates still satisfied, an identical selection is a no-op. A change needs `replace:true`, produces `reassigned`, and cannot follow claim.
3. Selection does not reserve capacity. Claim rechecks gates. `require-assignments` persists across restarts and disallows new unselected claims database-wide. The default is off. There is no public disable command. Even with policy off, an existing selection binds actor, provider and full model on claim, recovery and submission.
4. A matching coder can reclaim its unfinished step without a second claim event or new capacity. Earlier unselected claims remain bound to actor and provider without retroactive model checks. Review requires a different actor **and** provider under case-insensitive comparison. The host must use canonical names; the tracker does not resolve aliases.

## Broker rules

- Unix only. `org-work-broker serve --config FILE` reads a JSON object of at most 64 KiB with `binary`, `database` and 1–32 `endpoints`. Each endpoint has a unique `socket` path, `role`, `actor`, `provider`, qualified `model`, and `roster` only for the orchestrator. Permit only coder, reviewer and orchestrator. See the [configuration and path restrictions](../../cmd/org-work-broker/README.md).
- Reject unsafe paths and existing socket entries; roll back earlier bindings if a later bind fails. `connect --socket PATH` requires an owner-matching mode `0600` Unix socket. No client-supplied backend arguments or environment are accepted.
- Start at most four children per endpoint. Excess connections close. Relay bytes without interpreting JSON. Reject an input line exceeding 1 MiB excluding newline. Input EOF closes backend stdin while allowing final stdout. Session lifetime is four hours, write deadline 30 seconds and post-EOF grace 15 seconds. Reap the direct child on exit. A closed connection is not an MCP success result.

## Verification and references

- Run `go test ./cmd/org-work ./internal/mcp ./internal/ledger ./acceptance` and, on Unix, `go test ./cmd/org-work-broker`. Exercise wrong identities, explicit replacement, restart recovery, role tool sets, occupied socket rollback and relay EOF.
- Rationale: [ADR-0006](../adr/0006-fixed-worker-identities.md).
- Context: [worker design](../design/workers.md), [phase 3](../plans/roadmap.md#phase-3).
