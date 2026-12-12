# Spec: Integrated GitHub reconciliation

For a [tracker](tracker.md) step with integration, only the coordinator can
record PR, CI and merge observations. It cannot merge a PR.

## Interface

An integrated code step has an `integration` object with exactly these seven
string fields. Neither repository component may be `.` or `..`.

| Fields | Constraints |
| --- | --- |
| `head`, `base`, `path` | `[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}`; reject `..`, empty slash components, leading dots in components and components ending in `.` or `.lock`. Head and base must differ. |
| `check`, `artifact`, `label` | `[A-Za-z0-9][A-Za-z0-9_. -]{0,99}` |
| `content` | 1–65,536 UTF-8 bytes; exact match including final newline |

The coordinator [MCP](workers.md) exposes `board()`, `due_work()` and
`reconcile_step(plan,key)`. `due_work()` returns full integrated rows in
`reviewed`, `ci` or `ready-for-human`, in board order. An unknown step is a
tool error. Otherwise reconciliation reports one of:

| `status` | Other fields | Meaning |
| --- | --- | --- |
| `advanced` | `state`, `pr`, `evidence` | One observation committed; state is the new state |
| `waiting` | `state`, `reason` | Pending review, missing or unfinished check, pending workflow or awaiting merge |
| `blocked` | `state`, `reason` | No integration, failed verification, remote error or local conflict |
| `done` | `state: "done"` | Already finished integrated step |

## Rules

1. Resolve the bound PR by number. If unbound, search all states by owner and head branch. Multiple results block. If none, first verify the branch tip equals the reviewed SHA, then create with approved branches, first 240 characters of the brief and `done` text. Fetch the resulting PR. Every actionable stage requires matching number, canonical URL, same repository on both sides, approved refs, exact head and either open/unmerged or closed/merged status.
2. **`reviewed`:** record `pr` with URL evidence and stop. Never replace a closed-unmerged PR.
3. **`ci`:** require one matching latest GitHub Actions check on the reviewed head, completed with `success`. Require one completed `pull_request` workflow run matching suite, head, branch, repository and PR membership. Success is checked on the named check, not the workflow conclusion.
4. Require one unexpired named artifact from that run, at most 8 MiB. For a rerun its creation must not precede the current attempt start. Require exactly one regular ZIP entry at the approved path with the approved size and bytes. Other paths do not count. Re-fetch the PR, add the approved label only if absent and not merged, then re-fetch and require the label and unchanged head. Record `green` with JSON text containing `run,attempt,artifact,check,label`.
5. **`ready-for-human`:** require the label. Wait for merge. Require `merged_by.type == "User"`, a nonempty login, valid merge SHA and the approved base as default branch. Its current tip must equal the merge or compare `ahead` of it. Require an ordinary base64 file with exact approved content at both revisions (once if equal). Record `merged` with JSON text containing `merge,default_head,merged_by`.
6. Before committing, compare plan, key, integration, state, head and PR with the snapshot used for GitHub calls. A conflict must not advance the step. If execution stopped after PR creation or labeling, retry by rediscovering remote state, not by assuming local success.

## Verification and references

- Run `go test ./internal/coordinator`. The [fake GitHub tests](../../internal/coordinator/reconcile_test.go) exercise interrupted writes; [evidence tests](../../internal/coordinator/evidence_test.go) cover incorrect provenance, changed heads and merge evidence.
- Rationale: [ADR-0005](../adr/0005-head-bound-evidence.md).
- Context: [vision](../design/vision.md), [tracker design](../design/tracker.md), [phase 2](../plans/roadmap.md#phase-2).
