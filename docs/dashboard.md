# Live work dashboard

The CLI binary serves a [read-only view](specs/tracker.md#dashboard) of the
[tracker](design/tracker.md). **Specify a loopback address for local use.**
There is no login, viewer install or CDN requirement.

```sh
bin/org-work --db /path/to/existing.sqlite3 dashboard --addr 127.0.0.1:8080
```

Open `http://127.0.0.1:8080/` locally. The process prints its bound IP and
port, including when started with port `0`. Stop it with **Ctrl+C** or send it
`SIGTERM`; it closes live streams during shutdown.

The default, `0.0.0.0:8080`, listens on every IPv4 interface. **Anyone who can
reach it can read the displayed ledger data**, including titles, evidence,
worker identities, and activity. This dashboard provides plain HTTP, not TLS.
Use loopback for local viewing or choose a network where that data is okay to
share. The dashboard opens an existing file in SQLite read-only/query-only
mode, never initializes or migrates it, and serves no write API. A missing,
empty, or unusable database fails at startup. Without `--db`, it uses the CLI
default. Pass the path explicitly to avoid serving the wrong file.

The page initially renders from a SQLite snapshot. One shared poller reads
committed changes about once a second and sends Datastar SSE patches through
`/events` only when the displayed snapshot or its health changes. The client
reconnects with backoff and gets a complete current snapshot, not a replay.
“Disconnected” or “Ledger unavailable” means the board shows the last
available snapshot. Historical events are capped at the latest 24. Arrows in
step cards point from each prerequisite to its dependent step. A worker
selection is not a claim. A historical ledger can contain claims without a
recorded model.

- **Queued steps** include normal waits for a prerequisite, a capacity slot, worker selection or a busy worker. Check the listed limits before investigating a missing assignment.
- **Blocked steps** include missing prerequisites, unfamiliar blockers and operator interventions such as holds, parks and [pauses](specs/tracker.md#step-pauses). A paused card shows its previous phase, reason and prior event ID. Use `history PLAN`, not that prior ID, to find the event for unpause. A paused step uses no active slot or worker, but a submitted head still counts against the repository branch limit.
- **Needs a human** counts approvals, eligible manual verification and merges. The dashboard cannot perform these actions.

## Disposable browser demo

From the repository root, with Go and `sqlite3` on your PATH, use the
[synthetic dashboard fixture](../examples/dashboard-demo.sql):

```sh
CGO_ENABLED=0 go build -mod=readonly -o bin/org-work ./cmd/org-work
DEMO_DIR=$(mktemp -d)
DEMO_DB="$DEMO_DIR/dashboard.sqlite3"
bin/org-work --db "$DEMO_DB" board >/dev/null
sqlite3 "$DEMO_DB" < examples/dashboard-demo.sql
printf 'Demo database: %s\n' "$DEMO_DB"
bin/org-work --db "$DEMO_DB" dashboard --addr 127.0.0.1:0
```

Open the URL using the logged port. The fixture contains a completed
prerequisite, an outstanding one, a repository capacity blocker, a step
waiting for a human, and a proposal without steps. Try the prerequisite links
and open **Completion criteria, worker & delivery** on `sample-export`.
In a second terminal, use the printed **demo** database path (not your live
ledger):

```sh
bin/org-work --db /path/printed/above/dashboard.sqlite3 propose \
  'Live update from a second process' 'Disposable browser demo'
```

Within a poll interval or two, the new plan and activity should appear without
a page reload and the open step detail should stay open. Try a phone-width
viewport and confirm the dependency links and status labels still work.
Stop the server, wait for the page to say **Disconnected**, then restart it
with the same demo path and explicit port to see it reconnect and refresh.
Stop it again when done; the temporary directory can be discarded.

## Embedded frontend dependency

The CSS and templates are original. The embedded Datastar bundle is the
unmodified JavaScript from [Datastar v1.0.5](https://github.com/starfederation/datastar/releases/tag/v1.0.5),
commit [`fb03989a5fbb5584d15198e1a4bac151a848ef08`](https://github.com/starfederation/datastar/commit/fb03989a5fbb5584d15198e1a4bac151a848ef08),
under the MIT license. The original license accompanies the bundle in
[the assets directory](../internal/dashboard/assets/datastar-LICENSE.md) and is served at `/assets/datastar-LICENSE.md`.
To verify the vendored files, compare `shasum -a 256` against:

| Upstream path | SHA-256 |
| --- | --- |
| [`bundles/datastar.js`](https://github.com/starfederation/datastar/blob/fb03989a5fbb5584d15198e1a4bac151a848ef08/bundles/datastar.js) | `7380e0344b7f937d80ad70ededa1c28578173157ee4748be1850991491d911fd` |
| [`LICENSE.md`](https://github.com/starfederation/datastar/blob/fb03989a5fbb5584d15198e1a4bac151a848ef08/LICENSE.md) | `17da0e216d3c6a819526f5b72a6a44d84d34bcd9beb4191ac6af89c1508ef08f` |
