# org-work

This Go project records human-approved work, dependency gates, worker identity, exact-head review and delivery evidence. Start at [docs/README.md](docs/README.md). It is the tracker, not a fleet installer or an agent runtime.

`AGENTS.md` is canonical. `CLAUDE.md`, `GEMINI.md`, `.cursorrules` and `.github/copilot-instructions.md` are symlinks to it; `.claude/skills` links to `.agents/skills`. Edit the canonical files. See [ADR-0002](docs/adr/0002-agent-portable-instruction-surface.md).

## Skills

- [Verify a ledger or handoff change](.agents/skills/verify-workflow/SKILL.md): use for changes to transitions, role capabilities, recovery or delivery evidence.

## Code conventions

- Keep the standard build CGO-free. `cmd/` owns argument parsing and process boundaries. Keep SQLite queries and state changes in `internal/ledger`. Follow `stepTx` in `internal/ledger/transitions.go`: check mutable preconditions and write the transition and audit event together. Do not hold a transaction open during a network request.
- Proposing or accepting work must never make it runnable. Keep approvals, capacity changes, manual verification and operator attestations out of MCP. Fix the actor and provider at server launch, not in tool arguments. Exercise both allowed and denied calls in `internal/mcp` and `acceptance`.
- Require the submitted commit for review, CI and merge observations. Changed commits need fresh review. Keep the integrated coordinator's proof checks distinct from non-integrated operator observations. Test interruption after remote success but before local commit.
- Keep dashboard and hint readers read-only against an existing ledger. Treat notification payloads as data: match the current ledger row before acting. A human-ready label does not authorize a merge.
- Use temporary private directories, fake network transports, synthetic identities and injected clocks for tests. No live writes, live credentials or real operator state. Wait on a condition rather than sleeping to hide a race.
- `make verify` builds all commands and runs the repository, Go and Pine checks. Use `make ci BASE=origin/main` for the base-relative corrections check and advisory changelog. Run `go test -race ./internal/ledger ./cmd/org-work-broker` with a race-capable toolchain for concurrency or transport changes. Don't weaken a check to get a green build.

## Repository boundary

- Keep deployment inventories, credentials, OAuth files, local paths, personal evidence, real rosters, generated executables, caches, private ledgers, sidecars and backups out of Git. Include only small reviewed synthetic fixtures. Do not import live trial directories or nested repositories.
- Preserve `docs/PORTING.md` as the original baseline. The current [specs](docs/README.md#specifications) document extensions. Keep embedded frontend assets and their provenance, checksums, and license together.
- No autonomous merges, tags or releases. No current versioned release process. The host chooses real models, grants repository access and protects the operator account; never treat a launcher string as cryptographic attestation.

## Governance and dependencies

- Use the tool pins in `mise.toml` and `mise.lock`; regenerate locks with mise and review checksums. `go.mod` and `go.sum` select the Go dependencies. Dependencies and SHA-pinned Actions are checked monthly by Dependabot. Review the permissions and exact pins of all workflows. No installation-specific credentials are necessary for CI.
- The risk map in `.github/risk-paths.json` uses schema v2. Add high-impact paths with a category and reason. `level:L1` and `level:L2` imply `risk:high`; document matched paths and safety in the PR. The triage caller uses the pinned `frostyard/core` workflow. Do not put untrusted PR code in a privileged workflow.
- Do not edit the vendored `scripts/lib/risk-paths.mjs`, `scripts/lib/check-readme.mjs` and `scripts/check-corrections.mjs` in isolation; the template gate checks their digests. See [org decisions](docs/org-adrs.md).
- Blocking review feedback gets a regression guard and one durable record per correction following [.memory/README.md](.memory/README.md). The original records belong to the template. With a base supplied, `make ci` rejects removal or renaming and permits filling a previously empty `promoted_to` field. Changelog fragments are advisory; no release stream is configured.

## Documentation

Start from the appropriate `TEMPLATE.md`. Record why in a numbered ADR, how in a living design, exact behavior in a spec and sequencing in a plan with observable completion criteria. Supersede accepted decisions with a new ADR; don't quietly rewrite history. Link each affected ADR, design, spec and roadmap phase in both directions and index every page in [docs/README.md](docs/README.md). Use relative paths, absolute dates and verified behavior. Distinguish implementation from proposed host work.
