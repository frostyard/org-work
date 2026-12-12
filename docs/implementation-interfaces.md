# Implementation map

The [porting baseline](PORTING.md) describes the original tracker. Follow the
[Go contracts](README.md#specifications) for extensions and the [maintainer
checklist](new-repository.md) for verification. Paths below are relative to
the module root.

| Source | Responsibility | Contract or guide |
| --- | --- | --- |
| [cmd/org-work](../cmd/org-work/) | CLI parsing, database opening mode, MCP launch configuration, roster validation and `ci-wake` filtering | [Tracker CLI](specs/tracker.md) |
| [internal/ledger](../internal/ledger/) | SQLite schema, batch and manifest validation, state and assignment transitions, snapshots, gates and audit | [Tracker design](design/tracker.md) |
| [internal/coordinator](../internal/coordinator/) | GitHub API requests, PR resolution, check/run/artifact proof and merge verification | [Coordinator](specs/coordinator.md) |
| [internal/mcp](../internal/mcp/) | Fixed-capability stdio servers, input schemas and wire results | [Worker roles](specs/workers.md) |
| [cmd/org-work-broker](../cmd/org-work-broker/) | Optional Unix listener, fixed backend launches and stdio relay | [Broker guide](../cmd/org-work-broker/README.md) |
| [internal/dashboard](../internal/dashboard/) | HTML projection, embedded assets, shared poller and server-sent events | [Dashboard](dashboard.md) |
| [cmd/org-work-hints](../cmd/org-work-hints/) | Existing-ledger-only projection of pending reviews and human handoffs | [Handoff contract](specs/handoffs.md) |
| [pine](../pine/) | Optional source, receipt handling, receiver, label helper and broker examples | [Integration scope](pine-integration-proposal.md) |
| [acceptance](../acceptance/) | Executable tests with temporary ledgers and separate MCP processes | [Roadmap outcomes](plans/roadmap.md) |

## Boundaries to preserve

- Single-plan acceptance and approval use the batch machinery with a single member. Keep validation of immutable input outside the write lock and mutable checks inside it.
- `Store.Pause` and `Store.Unpause` are [operator-only](specs/tracker.md#step-pauses). Both take the latest step event ID and a reason. Only pause takes the current phase and head; translate the CLI `-` to an empty SHA. The board's `pause.event` predates the pause, so it cannot authorize unpause.
- `Store.QueueHold` is [operator-only](specs/tracker.md#queue-holds). Pass the exact CLI action (`hold-assignment`, `hold-ci` or `resume-held`), the latest positive step event ID and a reason. Leave unused fields empty or zero. Only `hold-ci` takes the current SHA, PR and optional fix pair.
- `Store.Observe` with no expected snapshot accepts only operator attestations on non-integrated steps. A coordinator supplies the original integrated snapshot for a transactional comparison. Never perform GitHub I/O while holding a ledger transaction. All three observations use the reviewed **head** SHA; the merge SHA belongs in evidence.
- The claim result is not a board row. `ci-wake` selects every CI row; `due_work()` selects integrated delivery work. Neither query is a Pine hint or a claim.
- Tests replace the GitHub HTTP transport or simulate host APIs. Neither a passing fixture nor a checked-in example implies a deployed service.
