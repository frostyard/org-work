<!-- readme-kind: tool -->
# org-work

A local work ledger for maintainers who coordinate coding agents across repositories. Approve a specific plan, see what can start, and recover unfinished work without reconstructing a chat session.

**Status:** pre-release. Build from source; no packaged release yet.

**Documentation:** [Guides, contracts, decisions and roadmap](docs/README.md)

## What it does

A proposal is not permission to implement it. A human approves a pinned revision and its steps; the ledger enforces dependencies, capacity and worker identity. An independent reviewer passes or rejects one exact commit. When that commit changes, the review must happen again. A green check is not a merge.

- `org-work` provides the operator CLI, role-scoped Model Context Protocol (MCP) servers, optional GitHub reconciliation, a CI polling command and a live read-only dashboard.
- `org-work-broker` connects Unix clients to fixed role identities over local sockets.
- `org-work-hints` projects pending review and human handoffs for an event source such as [Pine](pine/README.md).

The host supplies models, working copies, credentials and scheduling. The ledger uses SQLite through `modernc.org/sqlite`; no database service or C compiler is needed for normal builds. The tracker never merges a PR.

## Install

On Linux or macOS, from a clone with symlinks enabled, install Make and [mise](https://mise.jdx.dev/). Review the [tool pins](mise.toml) before trusting them. With mise active:

```sh
mise install --locked
make build
bin/org-work --help
```

For the main command alone, use the Go version in [go.mod](go.mod) and run `CGO_ENABLED=0 go build -trimpath -o bin/org-work ./cmd/org-work`.

## Use

Try a disposable library, release and consumer plan. This example creates local rows only. The example revision illustrates the required URL format; the CLI does not fetch or compare its contents. Use a real immutable revision and its matching manifest for actual work.

```sh
state=$(mktemp -d)
db="$state/demo.sqlite3"
bin/org-work --db "$db" propose 'Publish v2' 'Library and consumer need the same contract'
bin/org-work --db "$db" accept 1
bin/org-work --db "$db" approve 1 https://github.com/example/library/blob/0123456789abcdef0123456789abcdef01234567/docs/plan.md examples/contract.json
bin/org-work --db "$db" board
bin/org-work --db "$db" history 1
bin/org-work --db "$db" dashboard --addr 127.0.0.1:8080
```

Open [the dashboard](http://127.0.0.1:8080/) and follow the dependency links. Only the library step has no prerequisites. Stop the dashboard with Ctrl+C. The manual release step requires evidence before the consumer can start.

Always put `--db` before the command. Without it, commands use `~/.local/state/org-work/pilot.sqlite3`. Acceptance records intent without creating steps. `approve-batch` imports an explicit list of accepted plans atomically. See the [operator contract](docs/specs/tracker.md) for the format and transitions.

For a read-only MCP client, use `bin/org-work --db /absolute/path/to/ledger.sqlite3 mcp --role observer` with an existing ledger. For named implementers, follow the [assignment guide](docs/assignment-rollout.md). The [GitHub coordinator](docs/specs/coordinator.md) verifies PR, check, artifact and human merge evidence for opted-in steps. Use the operator evidence path for other steps.

## Privacy

Keep ledgers, credentials and real worker configurations outside the checkout. **The dashboard has no authentication.** Its default address is `0.0.0.0:8080`; use the explicit loopback address above for a private preview. Anyone who can reach the listener can see plan evidence and activity. MCP roles limit exposed operations, not what a user with direct database access can do.

## Develop

```sh
make verify
make ci BASE=origin/main
```

These checks build all commands and exercise the Go, Node and Python suites, documentation links and repository gates. Tests use disposable ledgers, synthetic identities and fake GitHub responses. They need no live agent, GitHub login or deployed database. Dependency downloads may require network access.

## Where to go next

- [Contributor instructions](AGENTS.md) and [documentation index](docs/README.md)
- [Original specification](docs/PORTING.md) and [implementation map](docs/implementation-interfaces.md)
- [Unix broker](cmd/org-work-broker/README.md) and [dashboard demo and asset credits](docs/dashboard.md)
- [Security policy](SECURITY.md) and [MIT license](LICENSE)
