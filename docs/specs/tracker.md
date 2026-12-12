# Spec: Tracker CLI, ledger and dashboard

This is the Go contract for operators and consumers of board snapshots. The
[porting baseline](../PORTING.md) describes the original single-plan wire
format. This spec also covers explicit batches, managed selections and HTTP.

## Interface

Run `org-work --db PATH COMMAND ...`. Successful one-shot CLI operations print
JSON. Invalid requests exit nonzero with an error on stderr. `PLAN` is a
positive integer. `SHA` is exactly 40 lowercase hexadecimal characters.

| Command | Result |
| --- | --- |
| `propose TITLE EVIDENCE` | Integer ID; both arguments must be nonblank |
| `accept PLAN` or `accept-batch PLAN [PLAN ...]` | `{"recorded":true}` |
| `approve PLAN REVISION MANIFEST_FILE` or `approve-batch FILE` | Same acknowledgment |
| `limits ACTIVE BRANCHES HUMAN` | Same; positive integers, initially `3 1 3` |
| `verify-manual PLAN KEY EVIDENCE` | Same; operator only |
| `observe PLAN KEY pr\|green\|merged SHA EVIDENCE` | Same; non-integrated steps only |
| `require-assignments` | Same; see [worker policy](workers.md) |
| `recover PLAN KEY EXPECTED_EVENT ACTION REASON [TARGET]` | Same; [operator only](#claim-recovery) |
| `hold-assignment PLAN KEY EVENT REASON` | Same; [operator only](#queue-holds) |
| `hold-ci PLAN KEY EVENT SHA PR REASON [FIX_PLAN FIX_KEY]` | Same; [operator only](#queue-holds) |
| `resume-held PLAN KEY EVENT REASON` | Same; [operator only](#queue-holds) |
| `pause PLAN KEY EVENT PHASE SHA_OR_DASH REASON` | Same; [operator only](#step-pauses) |
| `unpause PLAN KEY EVENT REASON` | Same; [operator only](#step-pauses) |
| `board` | `{plans,steps,limits}`; arrays ordered by ID and by `(plan,key)` respectively |
| `history PLAN` | Event array in increasing event ID order |
| `ci-wake` | `{wakeAgent,steps}`; every `ci` row in board order, full fields, independent of integration; `false` and `[]` if empty |

### Approval input

`approve` takes a file containing a nonempty JSON manifest array. `approve-batch`
takes a nonempty array of objects with exactly `plan`, `revision` and `manifest`;
the manifest is inline, not a filename. For example:

```json
[
  {
    "plan": 1,
    "revision": "https://github.com/example/plans/blob/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa/release.md",
    "manifest": [
      {"key":"publish","repo":"example/lib","brief":"Publish the release","done":"Tag resolves","deps":[],"kind":"manual"}
    ]
  }
]
```

- Revision: `https://github.com/OWNER/REPO/blob/SHA/PATH`, nonempty path without whitespace, `?` or `#`. Approval does not fetch this URL.
- Required step fields: `key`, `repo`, nonblank strings `brief` and `done`, and array `deps`. Keys and each component of `owner/name` match `[A-Za-z0-9_.-]+`. Store repositories in lowercase. Keys are unique per plan; forward dependencies are valid, unknown keys and cycles are not.
- Optional `kind` defaults to `code`; the alternative is `manual`. Only code can specify [integration](coordinator.md). Reject unknown and duplicate object fields. See the [mixed manifest](../../examples/contract.json).

## Rules

1. Plans move `proposed → accepted → approved → completed`. No steps exist before approval. Every selected ID must be in the required source state. A duplicate ID, bad manifest or wrong state must leave the entire operation's rows and events unchanged. No wildcard or reapproval is available.
2. `board` reads one snapshot. Each step carries `plan,key,repo,brief,done,deps,kind,state,coder,provider,sha,pr,integration,blockers`. `deps` and `blockers` are arrays; absent integration is `null`; absent [assignment](workers.md), [recovery](#claim-recovery), [hold](#queue-holds) and [pause](#step-pauses) are omitted. Coder, provider, SHA and PR start null.
3. Queued rows list `Waiting for KEY` in dependency order for unmet prerequisites. For queued code append, in order, `Human review queue full` at the `ready-for-human` cap, `Active work limit` at the combined `coding/review/reviewed/ci/ci-rework` cap, then `Repository branch limit` at the combined active, `ready-for-human`, `ci-held` and **submitted** `paused` cap for that repo. Count across plans. `parked`, `assignment-held`, `ci-held` and `paused` have nonempty blockers. Other nonqueued states have no blockers. Actor availability is checked separately at selection and claim.
4. A claim starts eligible code in `coding`. A new head submitted by the bound coder on unpaused, unheld, unfinished work moves it to `review`, retaining any PR. The same head is a no-op except after rejection or in `ci-rework`, when it must fail. Independent review of that exact SHA with nonblank notes moves to `reviewed` on pass or back to `coding` on rejection.
5. Observations require nonblank evidence and the current submitted SHA, not a merge commit. `pr` binds `https://github.com/OWNER/REPO/pull/N` in the assigned repo (case-insensitive match, positive decimal N, no leading zero) and moves `reviewed → ci`. Rebinding requires the identical URL. `green` moves `ci → ready-for-human`; only `merged` moves that state to `done`. Integrated observations require the [coordinator](coordinator.md).
6. Manual verification requires a queued manual step, completed dependencies and nonblank evidence, not a capacity slot. It goes directly to `done`. Completing the last step completes its plan in the same transaction.
7. State transitions and assignment changes commit with their event. Limits, assignment policy, derived completion and idempotent retries do not add plan events. Repeated `ci-wake` reads neither acknowledge work nor call GitHub.

## Review receipts

The [reviewer tools](workers.md#scoped-reads-and-review-attempts) check the exact submitted head, operator approval, coder claim and independent reviewer identity under the write lock. An opening is the latest `submitted` or review-phase `unpaused` event for this **plan and step**. Its integer ID is the attempt, not the plan watermark or the review receipt ID.

- A verdict retains the existing event contract: `action` is `reviewed` (pass) or `coding` (reject), `actor` is the reviewer, `evidence` is JSON text `[provider,sha,notes]`. Its attempt is the immediately preceding event ID **filtered by plan and step**, not necessarily `id-1`.
- A block has `action: "review-blocked"`, `actor` equal to the reviewer and `evidence` equal to JSON text in this form:

```json
{"provider":"other","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","attempt":42,"reason":"scanner unavailable","missing":"scan result","completed":"unit tests passed","requires":"install pinned scanner"}
```

A block ends only that attempt. It records **no verdict**, changes no board row, consumes the same active and branch capacity as review and does not authorize a PR. A board row or review hint alone is therefore not an open attempt. Read `step_context` before dispatch. With an explicit attempt, a byte-equivalent repeat of the same outcome from the same actor/provider while its receipt is still current is a no-op. Without an attempt a duplicate verdict is rejected. See [ADR-0009](../adr/0009-review-attempts.md). Stale heads, superseded outcomes, other identities and conflicts fail. A same-SHA submission does not reopen an attempt.

For an eligible managed, non-integrated step, the operator may `pause` with the **block event ID**, phase `review` and exact head. After resolving the issue, `unpause` with the **pause event ID** opens a distinct attempt without losing evidence. Existing restrictions on paused, unmanaged and integrated work are unchanged. A different submitted head starts fresh review. SQLite triggers fence old verdict writers on blocked heads, including after unpause. Do not downgrade a writer to resolve a blocked receipt.

## Step pauses

A pause suspends a step **in its current phase**, without retiring the worker
or discarding evidence. This is an [operator CLI decision](../assignment-rollout.md#pause-and-continue-the-same-step),
not an MCP operation. Both commands require a nonblank `REASON` and the latest
positive event `id` for **this step** in `history PLAN`. Check the expected
step event and binding in the same transaction as the change and a single
`operator` event (`paused` or `unpaused`). A stale or invalid request must
leave the step and history unchanged.

- `pause` requires approved, managed, non-integrated code in exactly the supplied `PHASE`: assigned `queued`, `coding`, `review`, `reviewed`, `ci` or `ci-rework`. Match the exact current `sha`, using `-` **only** for null. Even `coding` may have a SHA after rejection. No nested pauses or pauses of parked or held work.
- The board reports `state: "paused"`, nonempty `blockers`, and `pause: {phase,reason,event}`. The strings are the previous phase and operator reason. The integer `event` is the **prior** step event ID supplied to `pause`, not the `paused` event ID. Keep the assignment, claimant, provider, SHA, PR and prior evidence. Release the worker and active slot; count a repository branch only when there is a submitted SHA. The step remains unfinished, cannot advance, and does not appear in `ci-wake`.
- `unpause` requires the current **`paused` event ID**. Check availability before restoring active work. A conflicting queued assignment for the original worker prevents a return to `coding`. On success remove `pause` and restore the same phase and binding, not a fresh claim, submission or observation. Normal checks still apply: an assigned `queued` step must pass claim gates, `ci` returns to `ci-wake`, and `ci-rework` still requires a different head. This is not `resume-held`, a release from a safety hold or permission to merge.

## Queue holds

Only the operator CLI may suspend or resume an approved code step. First
[verify the stopped task](../assignment-rollout.md#suspend-or-resume-queue-work).
These commands do not stop a worker, change the approved scope, retire an
actor or alter a [claim recovery](#claim-recovery) park or safety hold.

Use the latest positive event `id` for this **step** (`history PLAN` filtered
by `step == KEY`) as `EVENT`, and give a nonblank `REASON`. Check the event
and source state under the write lock. On success record one step event with
actor `operator` and action exactly the command name. A stale event or binding
must leave the step and history unchanged. Reread both views after an uncertain
result; never advance the expected ID automatically.

| Command and source | Board result | Capacity and evidence |
| --- | --- | --- |
| `hold-assignment` on `queued` with an assignment, before claim | `assignment-held` | Preserve the selection but suspend dispatch and claim. No active slot, branch slot or worker reservation. |
| `hold-ci` on `ci` with the exact submitted `SHA` and bound `PR` URL | `ci-held` | Preserve coder, assignment, review evidence, SHA and PR. Free the active slot but keep counting the repository branch. |
| `resume-held` on `assignment-held` | `queued` | Clear the hold, keep the original assignment and recheck normal gates before claim. |
| `resume-held` on `ci-held` | `ci-rework` | Count active work and the existing branch. The bound coder is busy and must submit a different head. |

`Step.Hold` is an optional `*Hold` serialized as `hold` with `reason` (string)
and, if supplied together, `fix_plan` (integer) and `fix_key` (string). Omit
empty fix fields. The optional fix reference identifies separate remediation;
it neither authorizes that work nor changes the dependency graph. Neither hold
expires, completes work, satisfies dependencies or resumes when a fix lands.

Keep `hold` on `ci-rework` until the new submission. Neither `ci-held` nor
`ci-rework` is a `ci-wake` target or accepts green evidence for the old head.
The new submission returns to `review` with the same PR. Require independent
review, PR observation and CI for the new head, then human merge as usual.

## Claim recovery

```text
org-work --db PATH recover PLAN KEY EXPECTED_EVENT ACTION REASON [TARGET]
```

This is an operator decision, **not an MCP tool**. Before acting, verify the
old worker has stopped and secure its checkout. A timeout is not proof. See
[operator precautions](../assignment-rollout.md#recovery-upgrade-and-rollback).

1. Inspect `board` and `history PLAN`. Filter history to events whose `step` equals `KEY`. Use the last matching `id` (a positive integer) as `EXPECTED_EVENT`, not the last plan event, a timestamp or a board version. Require a nonblank `REASON`.
2. Under the write lock, require that same latest step event and an approved, managed `code` step. Recover a bound `coding` claim, not an unclaimed selection or legacy unmanaged claim. An ordinary park retains the displaced assignment for subsequent release or reassignment. Reject integration, any SHA or PR, and **all** post-submission work, including `coding` after rejected review.
3. Commit the transition and one step event by `operator` together. Reject stale expectations and invalid transitions without changing the step or history. On a lost response, reread both views; never automatically retry with a newer event ID.

| `ACTION` | History `action` | Board result |
| --- | --- | --- |
| `park` | `parked` | `parked`, blocked until operator release or reassignment |
| `safety-hold` | `safety-held` | `parked`, immutable; no recovery action, selection or claim can reopen it |
| `release` | `released` | `queued`, no requested successor |
| `reassign` | `reassignment-requested` | `queued`, only `TARGET` may be selected |

Only `reassign` accepts and requires `TARGET`. It must match the [implementer
name format](workers.md#assignment-rules) and must not be retired. The CLI
checks syntax, not roster membership. A host UI must verify membership before
requesting reassignment; the orchestrator checks its own roster at selection.

Each action leaves the stored step `queued`, with `assignment` omitted and
`coder` and `provider` null. On `board`, a hold overrides that state with
`parked` and nonempty `blockers`; otherwise normal queue gates apply. A park
frees capacity but leaves the plan `approved` and dependent steps waiting.
Nothing approves, completes, dispatches or reserves work. A released or
retargeted step requires a [fresh selection and claim](workers.md#assignment-rules).

`Step.Recovery` is an optional `*Recovery` exposed as `recovery` on board rows:

| JSON field | Meaning |
| --- | --- |
| `action` | Recovery command action, distinct from the history verb |
| `reason` | Operator's reason |
| `previous` | Displaced `Assignment` (`actor,provider,model,reason,assigned_by`), not a live selection |
| `preferred` | Omitted when empty; **mandatory** successor after `reassign`, not a hint |
| `retired` | Array of actor names barred from this step, cumulative across recoveries |

## Dashboard

`dashboard --addr HOST:PORT` requires an existing nonempty, readable ledger;
it must not create or migrate one. The default is **`0.0.0.0:8080`**, plain
HTTP without authentication. Use [loopback for local viewing](../dashboard.md).
`GET /` returns HTML; `GET /events` streams Datastar patches, starting with the
current board and health. `/` and the three embedded assets also accept `HEAD`.
Unsupported methods on known routes return 405; unknown paths return 404.
Show up to 24 latest events. A refresh failure retains the last good board and
signals degraded health; recovery updates health even if the board is unchanged.
Count routine waits for selection, a busy worker, a prerequisite or capacity
as queued, not blocked. Show missing prerequisites, unexpected blockers,
pauses, parks and holds separately from normal waits. A paused step shows
the phase, prior event and reason, and is not counted as active.

## Verification and references

- Run `go test ./acceptance ./internal/ledger ./internal/dashboard`. Check batch rollback, two claims racing for one slot, stale heads, wake order, stream reconnect and failure recovery.
- Check competing recovery and submission, stale event IDs, rejection after submission, both hold types across restart, freed capacity and still-blocked dependents.
- Exercise pause/unpause across phases and restarts, stale event and head rejection, delayed worker writes, CI wake suppression, retained branch capacity and dashboard wait counts.
- Rationale: [ADR-0004](../adr/0004-transactional-ledger.md), [ADR-0005](../adr/0005-head-bound-evidence.md), [ADR-0008](../adr/0008-operator-claim-recovery.md).
- Context: [vision](../design/vision.md), [tracker design](../design/tracker.md), [phase 1](../plans/roadmap.md#phase-1), [claim recovery](../plans/roadmap.md#claim-recovery).
