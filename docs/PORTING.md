# Org-work: language-neutral implementation specification

Build a local work tracker that lets a human approve a cross-repository plan, agents implement and independently review its steps, and a fresh process pick up unfinished work without a chat transcript. The board answers four questions: which plans need a decision, which steps can start, why others are blocked, and which PRs await a human merge.

This specifies the **implemented pilot**, including the optional GitHub coordinator. The executable names, language, libraries and internal module boundaries may change. Preserve the state names, JSON fields, CLI operations, MCP tool names, role boundaries and recovery behavior below. No particular agent host or model is required.

## 1. Processes and authority

Deliver four entry points (subcommands of one binary are fine): a human operator CLI, a role-scoped stdio Model Context Protocol (MCP) server, a read-only CI wake check, and coordinator logic callable through MCP. All use the same local SQLite file, default `~/.local/state/org-work/pilot.sqlite3`, overridable by `--db PATH`. Create missing parent directories and initialize an empty database without resetting existing data.

The ledger is authoritative for assignments and progress. Repository Markdown at an approved commit is authoritative for plan intent; the human supplies the matching JSON manifest. Approval validates the reference and manifest locally, not the contents of GitHub. The agent host selects the actual model and grants filesystem/GitHub access. Roles are local capability separation, **not** authentication against someone who can write the database. The tracker neither executes briefs nor merges PRs.

## 2. Data and approval

| Entity | Durable fields |
|---|---|
| Plan | `id` (generated integer), `title`, `evidence`, `state`, `revision` (initially null) |
| Step | Composite identity `(plan,key)`; `repo`, `brief`, `done` (completion condition text), `deps`, `kind`, `state`, `coder`, `provider`, `sha`, `pr`. The last four start null. |
| Integration | Optional immutable configuration per step; absent configurations appear as `null` on the board. |
| Limits | Singleton `id: 1`; positive integer `active`, `branches`, `human`, initially `3, 1, 3`. |
| Event | Generated integer `id`, UTC timestamp `stamp`, `plan`, nullable `step`, `action`, `actor`, text `evidence`. Return history in increasing ID order. |

Propose with nonblank title and evidence to create a `proposed` plan. A human accepts it (`accepted`); only then can a human approve it (`approved`). Approval imports all queued steps and the revision in **one transaction**. Failure anywhere leaves the plan accepted, with no partial steps, configuration or approval event. There is no in-place edit or reapproval operation. To authorize different work, submit a new plan. Mark a plan `completed` when its last unfinished step becomes `done`.

The revision must match `https://github.com/OWNER/REPO/blob/SHA/PATH` with nonempty path. Here and below a SHA is exactly 40 lowercase hexadecimal characters; a name (owner, repository component or step key) matches `[A-Za-z0-9_.-]+`. The manifest is a nonempty JSON array. For example:

```json
[
  {"key":"build","repo":"example/library","brief":"Publish the v2 contract","done":"contract.txt contains v2 and a newline","deps":[],
   "integration":{"head":"contract-v2","base":"main","check":"contract","artifact":"contract-proof","path":"contract.txt","content":"v2\n","label":"ready-for-human"}},
  {"key":"tag","repo":"example/library","brief":"Tag the verified release","done":"Release tag resolves","deps":["build"],"kind":"manual"},
  {"key":"consume","repo":"example/app","brief":"Use the release","done":"Consumer tests pass","deps":["tag"]}
]
```

Keys are unique within the plan. Store `repo` as lowercase `owner/name`. `brief` and `done` must be nonblank. `deps` is an array of string keys in the same plan, including forward references; reject unknown keys and cycles. `kind` defaults to `code`; the only alternative is `manual`.

An `integration` is allowed only on code steps whose repository components are neither `.` nor `..`. Require **exactly** the seven string fields in the example:

- `head`, `base`, `path`: each matches `[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}`. No `..` substring, empty slash component, component starting with `.`, or component ending in `.` or `.lock`. Head and base must differ.
- `check`, `artifact`, `label`: each matches `[A-Za-z0-9][A-Za-z0-9_. -]{0,99}`.
- `content`: 1 through 65,536 bytes when UTF-8 encoded. Preserve exact bytes, including terminal newlines.

## 3. Ledger transitions

Perform each local transition, its precondition checks, and its audit insert atomically. Serialize competing claims, including claims on *different* steps competing for the last slot (the reference uses SQLite `BEGIN IMMEDIATE`, 15-second lock timeout). Never hold that transaction open while calling GitHub. On failure, return an error rather than recording progress.

| Operation | From → to | Rules |
|---|---|---|
| `claim` | `queued` → `coding` | Code only; dependencies done, capacity available, actor not already coding another step. Bind actor and provider. Same actor **and** provider reclaiming the same unfinished assignment gets the current row without another event, even after restart or when capacity is full. |
| `submit_patch` | Assigned, unfinished → `review` | Only the bound coder actor; record new SHA. A repeat of the current SHA outside `coding` is a no-op. After rejected review (`coding`), require a different SHA. A changed SHA invalidates previous review and CI progress even from `ready-for-human`; retain the bound PR URL. |
| `review` | `review` → `reviewed` if passed, otherwise `coding` | Require exact current SHA, nonblank notes, a different actor, and a different provider (case-insensitive comparison). A rejection does not unassign the coder. |
| `pr` | `reviewed` → `ci` | Bind the PR. URL must match `https://github.com/{assigned-repo}/pull/{positive-integer}` (no leading zero, case-insensitive match). If already bound, require the identical URL. |
| `green` | `ci` → `ready-for-human` | Record CI evidence for the reviewed head. This is not completion. |
| `merged` | `ready-for-human` → `done` | Record merge and completion evidence; dependents may now start. |
| `verify-manual` | `queued` → `done` | Operator only, manual step only, dependencies done and nonblank evidence. No coder, PR or capacity requirement. |

The three PR observations require nonblank evidence and the exact submitted head SHA (not the squash/merge SHA). For a non-integrated step, the operator attests to the PR, green checks, and merge plus completion condition. For an integrated step, **only** the coordinator verification below may record these observations; no attestation override.

**Blockers.** For queued steps list `Waiting for KEY` for each unmet dependency, in manifest dependency order. For code steps then append, in order, each applicable global start gate: `Human review queue full` if ready-for-human count ≥ `human`; `Active work limit` if coding + review + reviewed + ci count ≥ `active`; `Repository branch limit` if unfinished nonqueued steps in that repository (including ready-for-human) ≥ `branches`. Count across plans. Limits gate new claims, not transitions of existing work. Coder availability is checked separately at claim time, not reported on the board. Nonqueued steps always report `blockers: []`.

**Audit.** Plan events `proposed`, `accepted`, `approved` store respectively proposal evidence, empty string, pinned URL. `claimed` stores provider, `submitted` stores SHA, `reviewed`/`coding` store a JSON-encoded `[provider,sha,notes]`, `pr`/`green`/`merged` store a JSON-encoded `[sha,evidence]`, and `verified` stores manual evidence. Use the acting identity (`operator` for human operations); no extra event for limit changes, derived plan completion or idempotent retries.

## 4. Public interfaces

**Operator CLI:** accept `--db PATH` before the command. Print JSON on success; report invalid requests on stderr with nonzero exit.

```text
propose TITLE EVIDENCE                      -> integer plan ID
accept PLAN                                 -> {"recorded":true}
approve PLAN REVISION_URL MANIFEST_FILE     -> {"recorded":true}
limits ACTIVE BRANCHES HUMAN                -> {"recorded":true}
verify-manual PLAN KEY EVIDENCE             -> {"recorded":true}
observe PLAN KEY pr|green|merged SHA EVIDENCE -> {"recorded":true}
history PLAN                                -> array of event objects
board                                       -> {"plans":[...],"steps":[...],"limits":{...}}
```

`board` is a consistent snapshot: plans ordered by ID; steps by numeric plan then key; fields as in §2, with each step also carrying `integration` and `blockers`, and `deps` decoded as an array. An empty board still returns both arrays and current limits.

**MCP over stdio:** launch options `--role` (default `observer`), `--actor` (default `observer`), `--provider`. A non-observer role requires its own actor; coders and reviewers require a provider. Fix these at launch, never accept them as tool parameters. Every role exposes `board()`; expose **only** the following additional tools. Invalid calls are MCP errors, not successful acknowledgements.

| Role | Additional tools and results |
|---|---|
| observer | None |
| owner | `propose(title,evidence)` → integer plan ID |
| coder | `claim(plan,key)` → stored step row (for wire parity `deps` is JSON text here, without `integration` or `blockers`); `submit_patch(plan,key,sha)` → `"Recorded"` |
| reviewer | `review(plan,key,sha,passed,notes)` → `"Recorded"`; `passed` is boolean |
| coordinator | `due_work()` → full board rows for integrated steps in `reviewed`, `ci`, `ready-for-human`, in board order; `reconcile_step(plan,key)` → result below |

`plan` is an integer; identifiers, SHAs and free text are strings. Do not expose operator acceptance, approval, capacity controls, manual verification or attestations to any MCP role.

**CI wake check (the scheduler contract):** read the board and select *every* step whose state is exactly `ci`, integrated or not. Preserve complete board rows and ordering. Print one JSON line `{"wakeAgent":true,"steps":[...]}` or, if none, `{"wakeAgent":false,"steps":[]}`. No GitHub call, claiming, dequeueing, or acknowledgement. Repeated polls, including after downtime, return the same items until a ledger transition removes them. A new patch drops the old head from the queue; it reappears only after review and PR observation for the new head. This is distinct from coordinator `due_work()`. A host can run the check every five minutes against the same DB and wake an agent on true; no embedded scheduler is required.

## 5. Coordinator: reconcile one integrated step

Treat GitHub as a separate durable system. Reconcile **at most one** ledger transition per invocation. Use authenticated, noninteractive github.com API access scoped to the approved repository. The reference uses 45-second request timeouts and collection pages of 100; fail rather than assume uniqueness if 100 full pages have been consumed. The only remote writes are PR creation and adding the approved label.

1. **Select.** Unknown step is a tool error. Missing integration is `blocked` without contacting GitHub. Integrated `done` returns `done`; stages before `reviewed` return `waiting` with blockers or a reason about review.
2. **Resolve and validate the PR on every actionable call.** If bound, fetch by number. Otherwise search all PR states for `owner:head`; multiple matches block. Reuse the sole match, even if it then fails validation. If none exists, verify the approved head branch tip equals the reviewed SHA before creating a PR with approved head/base, first 240 characters of the brief as title and completion condition as body. Fetch the resulting PR. Require both branch repositories to equal the assigned repo case-insensitively (no fork), exact branch names, reviewed head SHA, canonical GitHub PR URL for its number, and open or merged status. Never reopen or replace a closed-unmerged PR. In `reviewed`, record `pr` evidence as that URL and stop.
3. **In `ci`, prove the check belongs to this patch.** Query latest check runs for the configured name on the reviewed SHA. None or an unfinished matching check means wait. Require exactly one, with matching name/SHA, app slug `github-actions` and completed conclusion `success`. Resolve exactly one `pull_request` workflow run by check suite and SHA; verify suite, SHA, event, head branch, head repository and PR number membership. Wait if the run has not completed. The success test is on the named check, not a separate workflow conclusion.
4. **Prove the artifact, then label.** Within that run require exactly one artifact of the approved name, not expired, reported size ≤ 8 MiB. On a rerun (`run_attempt > 1`), its creation time must not precede the current attempt start. Download its ZIP; require exactly one entry at the configured path, with exact size and UTF-8 bytes of `content` (no newline normalization; other entries need not match). Re-fetch and validate the PR. If the label is absent, add it only if not merged. Re-fetch, revalidate the head and require the label on readback. Only then record `green`; evidence is JSON text with `run`, `attempt`, `artifact`, `check` IDs/attempt number and `label`.
5. **In `ready-for-human`, prove completion.** Require the label still present. Wait for merge; never merge on behalf of the operator. Require `merged_by.type == "User"`, a valid merge SHA, and the repository default branch still equal to approved base. Fetch its tip SHA; it must equal the merge or GitHub compare `merge...tip` must report `ahead`. At both merge and current tip (once if equal), fetch the approved path; require an ordinary file returned as base64 whose decoded bytes exactly match `content`. Record `merged` with JSON text containing `merge`, `default_head` and `merged_by` (login).

Immediately before recording an observation, recheck local state, integration mode, PR binding where applicable, and reviewed SHA in the ledger transaction. A successful response is `{"status":"advanced","state":NEW_STATE,"pr":URL,"evidence":PROOF}`. An already finished integration returns `{"status":"done","state":"done"}`. For expected pending work return `{"status":"waiting","state":CURRENT_STATE,"reason":TEXT}`. Verification failures, ambiguous evidence and remote request errors return the same shape with `status:"blocked"`; neither status advances the step. These are reconciliation results, not persistent step states. If interrupted after a remote write but before commit, rediscover the PR or label on the next call rather than duplicating it or skipping verification.

## 6. Acceptance suite for a port

Use temporary databases, separate server processes for restart tests, a real stdio MCP client, and a fake GitHub service whose state survives coordinator restarts. No live repository or credentials should be needed to pass.

| Exercise | Observable pass condition |
|---|---|
| Approve before acceptance; then try a duplicate key, unknown dependency, cycle, or invalid integration. | Rejected; no partial manifest or approval event. A corrected approval succeeds. |
| Race two actors for one eligible step; restart the winner's MCP process and reclaim. | One winner, same assignment and exactly one claim event. A competitor cannot recover it. |
| Set limits to `1,1,1`; advance an assignment to human-ready. Include a manual dependency in a second plan. | Human-ready frees the active slot but retains its repo slot and blocks new code starts via the human cap. Independent manual verification is still possible. |
| Reject head A, submit B, attempt stale review/green for A. Try same actor or same provider with different casing. | Only independent review of B advances; same-SHA retry cannot undo rejection. |
| Poll CI twice across restart, submit C, re-review C on the same PR, record green. | Wake sequence: true with B both times, false, true with C, false. Empty output has `steps:[]`. |
| Reconcile an integrated producer and dependent consumer. Interrupt after PR creation and after label addition, before local commit. | One PR and one label addition; retries advance one stage at a time. Consumer stays blocked until verified human merge and exact contract bytes on default branch. |
| Substitute fork/head, ambiguous check, unrelated run, old rerun artifact, CRLF for LF, absent label on readback, bot merge, or diverged default tip. | Report `blocked` without advancing. A pending check or a still-open correctly labeled PR awaiting merge reports `waiting`, not `blocked`. |
| List and invoke tools by role. Attempt operator observation on an integrated step. | Tool sets match §4, identity cannot be supplied by the caller, observer cannot reconcile, and attestation cannot bypass coordinator verification. |
| Import the optional [13-step sample](examples/frostui-phase-1.json); finish a smaller plan containing both code and manual steps. | Sample board has 13 steps; manual dependencies release only on evidence; smaller plan completes only after its last step. |

Out of scope: automated repository discovery, priority scoring, model routing, checkout/branch provisioning, plan revision diffs, worker reassignment, webhook delivery, and organization-wide schedule management. Do not substitute any of these for durable polling or human approval.
