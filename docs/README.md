# Org-work documentation

Start with the [project README](../README.md) to build the tool or the
[implementation map](implementation-interfaces.md) to find a code path. The
[roadmap](plans/roadmap.md) groups the implementation by observable outcomes.
These documents describe repository behavior, not a running installation.

## Guides and baseline

- [Maintainer checklist](new-repository.md) — verification, publication hygiene and hosted settings to check.
- [Implementation map](implementation-interfaces.md) — entry points, packages and trust boundaries.
- [Dashboard](dashboard.md) — loopback viewing, demo and frontend provenance.
- [Managed assignment rollout](assignment-rollout.md) — transition from direct claims to named selection.
- [Operator claim recovery](specs/tracker.md#claim-recovery) — parking, immutable safety holds, release and reassignment. Read the [upgrade and rollback precautions](assignment-rollout.md#recovery-upgrade-and-rollback) first.
- [Pine integration scope](pine-integration-proposal.md) — implemented notifications versus host responsibilities.
- [Original language-neutral porting specification](PORTING.md) — preserved baseline. Its optional 13-step fixture is not distributed here; use the [three-step example](../examples/contract.json) for a smaller mixed plan. See the current specs below for additions.

## Design

- [Product vision](design/vision.md) — draft, intended users and scope.
- [Tracker and delivery evidence](design/tracker.md) — SQLite transactions, views and GitHub verification.
- [Worker identities and Unix transport](design/workers.md) — direct MCP and brokered access.
- [Outstanding work and Pine handoffs](design/handoffs.md) — read-only projection, reminders and recovery.
- [Agent-ready repository](design/agent-ready-repository.md) — contribution and verification surfaces.

## Specifications

- [Tracker CLI, ledger and dashboard](specs/tracker.md)
- [Integrated GitHub reconciliation](specs/coordinator.md)
- [MCP roles, managed assignments and Unix broker](specs/workers.md)
- [Handoff projection, delivery and receipt](specs/handoffs.md)

## Decisions

ADRs 0001–0003 record repository conventions adopted on 2026-12-11. ADRs
0004–0007 document decisions already embodied in the implementation. ADR
0008 defines operator recovery of managed claims. Dates record adoption
here, not earlier development or deployment dates.

- [0001 — Record architecture decisions](adr/0001-record-architecture-decisions.md)
- [0002 — Agent-portable instruction surface](adr/0002-agent-portable-instruction-surface.md)
- [0003 — Verify gate, risk paths and corrections](adr/0003-verify-gate-risk-paths-and-corrections.md)
- [0004 — Commit approved work and progress in one local ledger](adr/0004-transactional-ledger.md)
- [0005 — Bind independent review and delivery evidence to the submitted head](adr/0005-head-bound-evidence.md)
- [0006 — Fix MCP identities at launch and persist implementer selection](adr/0006-fixed-worker-identities.md)
- [0007 — Notify from outstanding work, not from event history](adr/0007-snapshot-handoffs.md)
- [0008 — Retire stalled claims by explicit operator decision](adr/0008-operator-claim-recovery.md)
- [0009 — Separate unavailable evidence from a review verdict](adr/0009-review-attempts.md)
- [Org-wide decisions and applicable baseline](org-adrs.md)

## Plans

- [Phase roadmap and completion checks](plans/roadmap.md)

## Maintaining this index

Follow [AGENTS.md](../AGENTS.md). Start from the category template:
[decision](adr/TEMPLATE.md), [design](design/TEMPLATE.md), [spec](specs/TEMPLATE.md)
or [plan](plans/TEMPLATE.md). Supersede accepted decisions with a new numbered
ADR. Update living designs in place, change specs alongside implementation,
and give each phase a demonstrable outcome. Add new pages here and link
related decisions, designs, specs and plans in both directions.
