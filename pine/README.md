# Optional Pine handoffs

`org-work-handoffs.ts` is a polling source for a Pine host. It reports outstanding work, not a history of transitions. **A notification is not authorization.** The ledger owns approval, assignment and the current head. Neither the source nor the receiver claims work, records a review, attests CI or merges a PR.

## Read-only source and receiver

Build the dedicated reader from the repository root:

```sh
CGO_ENABLED=0 go build -trimpath -o bin/org-work-hints ./cmd/org-work-hints
```

The source takes `reader` (absolute path to that binary), `database` (absolute path to an existing org-work SQLite ledger) and optionally `every` (poll interval, default `1m`). For example:

```json
{
  "reader": "/opt/org-work/bin/org-work-hints",
  "database": "/srv/org-work/state/ledger.sqlite3",
  "every": "30s"
}
```

Configure these paths in trusted deployment settings, not from events. Grant only the read access needed for the reader and database, not GitHub credentials or the operator CLI. A missing or unreadable ledger is a failed poll, not an empty board. The source validates the whole snapshot before emitting and stores receipts for outstanding hints only. It retries outstanding reviews on startup and hourly, and human-ready notices daily. Delivery can repeat or be delayed; scan the current board for missed work.

Treat the event payload as untrusted JSON. To check one hint against a fresh snapshot, pass only the payload on stdin to `python3 pine/receiver.py --reader "$READER" --db "$DB"`. A `null` result or error means **take no action**. For a match, recheck the board, plan, step, state and SHA before acting:

- `review-needed`: a different actor on a different canonical provider must review the complete patch at that SHA against the pinned plan. Use the reviewer's own fixed identity. If the patch, model or reviewer endpoint is unavailable, leave the step in review.
- `human-ready`: also verify the bound PR and current head. This is a prompt for human inspection, not permission to merge.

## Optional GitHub label writer

`label_ready.py` runs separately from the read-only source. **Both modes can write to GitHub.** There is no default database, target repository or `gh` executable. Only enable it where the operator has reserved the existing `ready-for-human` label for this workflow. Use a trusted, authenticated GitHub CLI with minimal permissions on the approved repositories.

Supply all of these arguments from trusted deployment configuration, never from a payload or a PR:

- `--db ABSOLUTE_LEDGER` — existing org-work database, opened read-only.
- `--gh ABSOLUTE_GH` — fixed path to the `gh` executable. The target host is `github.com`.
- `--repo OWNER/NAME` — exact repository, repeat for each permitted target. No wildcard or implied organization-wide grant.

By default the script reads one `human-ready` hint on stdin. It can add the label only for a uniquely bound, approved, ready step with the same SHA on an open, same-repository PR. Stale hints do not remove labels. With `--poll ABSOLUTE_CURSOR` it instead reconciles a bounded batch of tracked PRs and **can also remove** stale labels. Use a dedicated cursor file in a private writable directory and serialize poll runs. Polling skips unbound, ambiguous and coordinator-managed targets; it does not search for orphan labels.

The worker checks the ledger and GitHub again around a mutation. Label writes are not atomic with head changes. Treat `unconfirmed` as an unresolved result and recheck; a label is never merge authority.

## Broker examples

`implementers.json` contains synthetic actor/model pairs, not a list of installed providers. `stage_broker.py` only prints sample broker JSON. It does not copy files, change permissions or install a service. It takes absolute `--binary` (org-work executable), `--db`, `--sockets` (socket directory root) and `--roster` (intended private roster location) paths. Replace the demo identities and verify actual model bindings before using a private configuration. See [broker requirements](../cmd/org-work-broker/README.md) for socket isolation and file permissions.

`probe_broker.py --socket ABSOLUTE_SOCKET --role coder|reviewer|orchestrator` checks a single trusted endpoint's tool list and reads its board. It does not test worker isolation or model identity. Neither helper is needed for the source or tests.

## Local tests

From the repository root on a POSIX system, use Go as specified in `go.mod`, Node.js 24+ and Python 3.9+ with SQLite JSON functions. Put `go`, `node` and `python3` on `PATH`. No Pine instance, configured providers, existing DB, GitHub CLI or credentials are required.

```sh
CGO_ENABLED=0 go test ./cmd/org-work-hints
node --test pine/*.test.ts pine/*.test.mjs
python3 -B -m unittest discover -s pine -p 'test_*.py'
```

The Node tests simulate the Pine host. The end-to-end fixture builds temporary Go binaries and exercises real SQLite and role-scoped MCP calls through `testdata/call.py`. Use an executable temporary directory with a simple absolute path (`TMPDIR` if needed). The Python label tests use temporary databases and a fake GitHub CLI. These checks do not verify a deployed event subscription or a live GitHub write.
