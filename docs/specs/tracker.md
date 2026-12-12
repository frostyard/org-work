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
2. `board` reads one snapshot. Each step carries `plan,key,repo,brief,done,deps,kind,state,coder,provider,sha,pr,integration,blockers`. `deps` and `blockers` are arrays; absent integration is `null`; absent [assignment](workers.md) is omitted. Coder, provider, SHA and PR start null.
3. Queued rows list `Waiting for KEY` in dependency order for unmet prerequisites. For queued code append, in order, `Human review queue full` at the `ready-for-human` cap, `Active work limit` at the combined `coding/review/reviewed/ci` cap, then `Repository branch limit` at the active plus human-ready cap for that repo. Count across plans. Other states have no blockers. Actor availability is checked separately at selection and claim.
4. A claim starts eligible code in `coding`. A new head submitted by the bound coder on unfinished work moves it to `review`, retaining any PR. The same head is a no-op except after rejection, when it must fail. Independent review of that exact SHA with nonblank notes moves to `reviewed` on pass or back to `coding` on rejection.
5. Observations require nonblank evidence and the current submitted SHA, not a merge commit. `pr` binds `https://github.com/OWNER/REPO/pull/N` in the assigned repo (case-insensitive match, positive decimal N, no leading zero) and moves `reviewed → ci`. Rebinding requires the identical URL. `green` moves `ci → ready-for-human`; only `merged` moves that state to `done`. Integrated observations require the [coordinator](coordinator.md).
6. Manual verification requires a queued manual step, completed dependencies and nonblank evidence, not a capacity slot. It goes directly to `done`. Completing the last step completes its plan in the same transaction.
7. State transitions and assignment changes commit with their event. Limits, assignment policy, derived completion and idempotent retries do not add plan events. Repeated `ci-wake` reads neither acknowledge work nor call GitHub.

## Dashboard

`dashboard --addr HOST:PORT` requires an existing nonempty, readable ledger;
it must not create or migrate one. The default is **`0.0.0.0:8080`**, plain
HTTP without authentication. Use [loopback for local viewing](../dashboard.md).
`GET /` returns HTML; `GET /events` streams Datastar patches, starting with the
current board and health. `/` and the three embedded assets also accept `HEAD`.
Unsupported methods on known routes return 405; unknown paths return 404.
Show up to 24 latest events. A refresh failure retains the last good board and
signals degraded health; recovery updates health even if the board is unchanged.

## Verification and references

- Run `go test ./acceptance ./internal/ledger ./internal/dashboard`. Check batch rollback, two claims racing for one slot, stale heads, wake order, stream reconnect and failure recovery.
- Rationale: [ADR-0004](../adr/0004-transactional-ledger.md), [ADR-0005](../adr/0005-head-bound-evidence.md).
- Context: [vision](../design/vision.md), [tracker design](../design/tracker.md), [phase 1](../plans/roadmap.md#phase-1).
