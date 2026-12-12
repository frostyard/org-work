# Pine integration: proposal and implemented scope

The repository implements two notification types and supporting adapters. This
page retains the original proposal's path and distinguishes code from possible
host automation. It records no installation, subscription or authorization.

## Implemented handoffs

| Current approved code step | Hint | Consumer responsibility |
| --- | --- | --- |
| `review` | `review-needed` with plan, step and SHA | Recheck the head and arrange an independent review through the [worker roles](specs/workers.md). |
| `ready-for-human` | `human-ready` with the same fields plus PR | Recheck the binding before notifying the operator. Do not infer merge or completion. |

The [Go reader](../cmd/org-work-hints/main.go) reads an existing ledger rather
than invoking the general `board` command. The [source](../pine/org-work-handoffs.ts)
uses a current snapshot and host receipts, not an audit cursor. A review still
outstanding after restart can surface again. Human reminders follow a separate
interval. The [receiver](../pine/receiver.py) returns a current match or `null`;
errors and nonmatches mean stop. Never take executable paths or authority from
an event. See [handoff design](design/handoffs.md) and [exact retry rules](specs/handoffs.md).

## Separate optional operations

The [label helper](../pine/label_ready.py) can change GitHub labels on eligible
allowlisted PRs when explicitly invoked. It is not a polling-source permission.
Its bounded sweep is distinct from processing one hint; neither mode writes the
ledger. The [coordinator](specs/coordinator.md) owns integrated evidence. A
label alone is not proof of a passing check or human merge.

## Outside the source

No event automatically accepts or approves plans, assigns or claims work,
restarts a rejected coder, verifies manual work, reconciles GitHub, or merges.
`ci-wake` and `due_work()` are separate queries, not registered schedules.
Historical replay, additional dispatch rules and deployment policy are outside
these two notifications.

The [adapter guide](../pine/README.md) and [phase 4 checks](plans/roadmap.md#phase-4)
cover local verification. The simulated host tests do not establish delivery
by any installed daemon.
