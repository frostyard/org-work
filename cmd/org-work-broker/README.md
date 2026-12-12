# org-work-broker (Unix)

The owner runs `org-work-broker serve --config /absolute/path/broker.json` outside the worker sandboxes. A worker runs `org-work-broker connect --socket /absolute/path/to/its.sock` as its stdio MCP command. The socket is a **bearer capability**: the listener selects the entire identity; no selector, CLI arguments, executable, environment or database handle is accepted from the connecting worker.

Example shape (illustrative paths, not an installed configuration):

```json
{
  "binary": "/srv/org-work/bin/org-work",
  "database": "/srv/org-work/state/ledger.sqlite3",
  "endpoints": [
    {"socket":"/srv/org-work/coder/mcp.sock","role":"coder","actor":"code-1","provider":"a","model":"a/dev"},
    {"socket":"/srv/org-work/reviewer/mcp.sock","role":"reviewer","actor":"review-1","provider":"b","model":"b/review"},
    {"socket":"/srv/org-work/orchestrator/mcp.sock","role":"orchestrator","actor":"dispatch-1","provider":"c","model":"c/dispatch","roster":"/srv/org-work/control/roster.json"}
  ]
}
```

Each accepted connection starts the configured executable directly, with `--db PATH mcp --role ROLE --actor ACTOR --provider PROVIDER --model MODEL` and, only for the orchestrator, `--roster PATH`. The backend must support these flags and enforce MCP role permissions itself. Model/provider values are operator assertions, not model attestation. No `owner`, `operator`, `observer` or other role is accepted. Child cwd is `/`, environment is empty, and stderr is discarded rather than mixed into protocol output. Config is loaded once; identity changes require a restart. Keep the trusted executable, roster and other control files under operator control throughout service life.

**Host requirements**

- Use canonical absolute paths without symlinks (on macOS, e.g. `/private/tmp`, not `/tmp`). Create private directories beforehand. Config, existing DB and existing SQLite sidecars, and roster must be regular owner-private files in owner-private immediate parents (typically files `0600`, directories `0700`). The executable must be regular, executable, root- or operator-owned and not set-ID or group/world writable. Ancestors must be operator- or root-controlled and not group/world writable; a root-owned sticky temporary directory is allowed as an ancestor. The broker never provisions a DB or creates directories. Use a local filesystem with working Unix socket, SQLite locking and permission semantics; the operator must check ACLs and mounts, not just mode bits.
- Put each endpoint in a **separate dedicated private directory**. For a same-UID sandbox, expose *only* that socket for connection, with no ability to replace/write entries in the directory. Do not expose the state/DB (including sidecars and backups), other sockets, configuration, roster, privileged CLI, owner processes/FDs, credentials or another way to escape the sandbox. The broker does **not** create this sandbox. `0600` restricts other UIDs, not other unsandboxed processes of the same UID. Mutually untrusted local accounts, untrusted writers of path components, or a worker with ordinary owner shell access are not isolated by this program. Use explicit sandbox policy, including restrictions on `connect`, process inspection/signalling and delegation. An MCP client cannot elevate via this relay, but can use every capability of its assigned role.
- Bind fails on *any* existing entry, including a live or stale socket; no automatic takeover. Normal SIGINT/SIGTERM shutdown removes only the socket entries still matching the bound files. After a crash the owner must establish independently that no service owns the socket before removing a stale entry. If the socket path is too long for the OS, use a shorter private path.

**Transport and shutdown**

The relay preserves stdio bytes. Input EOF half-closes the Unix connection and closes backend stdin without discarding final stdout; backend exit terminates the client even if worker stdin is still open. Maximum 32 endpoints, four simultaneous children per endpoint; excess connections close immediately. Input is limited to 1 MiB per newline-delimited MCP frame (no JSON parsing). Sessions expire after four hours, stalled writes after 30 seconds; EOF gives a backend 15 seconds to finish. Cancellation requests SIGTERM, escalates after two seconds and reaps the direct backend process. Use the actual `org-work` executable, not a launcher that backgrounds processes. There is no separate error/status channel in MCP stdio: transport close may mean backend exit, capacity, limit, or shutdown; client exit status is not the backend's exit status. Reconnect/resume belongs to the host.

From the Go module root: `GOPROXY=off go test -race ./cmd/org-work-broker`. Tests run local socket listeners and a fixture executable in disposable private directories; they do not access a real ledger or provider.
