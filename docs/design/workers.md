# Worker identities and Unix transport

Living document. See [assignment rollout](../assignment-rollout.md) for the operator sequence.

## Overview

```text
trusted launcher ── org-work mcp (fixed role and identity) ── ledger

optional Unix transport:
client stdio ── broker connect ── dedicated socket ── broker serve
                                                      └── fresh org-work mcp
```

The same MCP backend enforces tool boundaries in both topologies. The broker
relays bytes; it does not interpret calls or grant a new role on request.

## Design

The orchestrator's server reads a roster at launch. The caller selects a
listed actor and supplies a reason. The server derives provider and model,
then the [tracker](tracker.md) records the selection and who made it. A
selection is visible on the board before the coder starts. The coder's own
server must match it at claim and submission. Review uses a separate actor
and provider; a model name alone does not establish independence.

[Operator recovery](../specs/tracker.md#claim-recovery) revokes a claim, not
the actor's credentials. The tracker keeps a per-step list of retired actors
across recoveries. A late session cannot reclaim the step or submit under its
old binding, and selecting the same actor again is forbidden. A requested
successor is a constraint on selection, not an assignment. No MCP role can
retire a claim, clear a hold or override these constraints.

With the broker, an operator-controlled configuration maps socket paths to
backend arguments. The listener binds all endpoints or rolls back its own
bindings. Each accepted session within the endpoint limit launches the fixed
executable without inheriting the service environment. The orchestrator's
roster **path** comes from broker configuration; the backend reads its contents
at MCP startup. Existing sessions keep their previous roster.

## Operational notes

Socket access grants the full role, including the board. The broker cannot
stop a process that can reach sibling sockets, directly write the database,
replace trusted files or launch another privileged server. Enforce that
boundary on the host. The broker is optional and Unix-only; it does not
provision a worker, authorize a checkout or verify the running model.

On disconnect, inspect the board rather than treating relay exit as a tool
result. Resume only a still-current selection or claim under its recorded
identity. Before operator recovery the host must verify the worker has
stopped, prevent stale launches and preserve the branch, checkout and any
uncommitted work. The ledger neither grants a new worker access nor moves,
resets or validates those files. Follow the [operator guide](../assignment-rollout.md).
If a socket entry survives a crash, establish that no listener still owns it
before considering removal. See [broker requirements](../../cmd/org-work-broker/README.md).

## References

- Rationale: [ADR-0006](../adr/0006-fixed-worker-identities.md), [ADR-0008](../adr/0008-operator-claim-recovery.md).
- Contract: [MCP, assignments and broker](../specs/workers.md).
- Built in: [phase 3](../plans/roadmap.md#phase-3). See also [claim recovery](../plans/roadmap.md#claim-recovery).
