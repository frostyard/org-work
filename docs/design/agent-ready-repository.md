# Agent-ready repository

Living document. The inherited repository conventions apply to the Go module
`github.com/frostyard/org-work` and its optional Pine adapters.

## Overview

Start with [AGENTS.md](../../AGENTS.md) for contribution rules and the
[implementation map](../implementation-interfaces.md) for code ownership.
Repository checks and product tests answer different questions: a complete
documentation index does not prove that a stale review fails.

## Design

| Surface | What to maintain |
| --- | --- |
| `AGENTS.md` and `.agents/skills/` | Edit canonical files, not the tool-specific symlinks. |
| [Documentation index](../README.md) | ADRs explain decisions, designs describe current code, specs define testable behavior and the roadmap groups outcomes. Each category has a template. |
| `cmd/`, `internal/`, `acceptance/` | Go entry points, implementation and black-box CLI/MCP scenarios. Keep synthetic fixtures independent of operator systems. |
| `pine/` | Optional source, receiver and supporting tools with host simulations. Do not check in installed host configuration. |
| [Makefile](../../Makefile), `scripts/`, `test/` | Verification entry points, pinned baseline checkers and tests including design-to-ADR backlinks. |
| [Risk paths](../../.github/risk-paths.json) and [corrections](../../.memory/README.md) | Review policy and one file per durable correction. The latter supersedes the older single-file layout described in ADR-0003. |

## Operational notes

Use the [maintainer checklist](../new-repository.md) for the test matrix and
hosted settings that cannot be established from source. ADR-0003 describes the
inherited baseline, not the full org-work toolchain. `make verify` builds the
Go commands, checks repository structure, documentation indexing, workflow
pins, risk paths, corrections, the root README and vendored checkers, and runs
the Go, Node and Python tests. `make check` invokes the verification gate;
`make ci BASE=<ref>` also checks corrections against a base.
Keep vendored checkers and their source hashes in sync. The repository's
own PR checks are distinct from the [coordinator](../specs/coordinator.md)
verifying an approved step in a target repository.

## References

- Rationale: [ADR-0001](../adr/0001-record-architecture-decisions.md), [ADR-0002](../adr/0002-agent-portable-instruction-surface.md), [ADR-0003](../adr/0003-verify-gate-risk-paths-and-corrections.md), [org-wide decisions](../org-adrs.md).
- Contracts: [repository baseline](https://github.com/frostyard/core/blob/main/docs/specs/repository-baseline.md), [root README](https://github.com/frostyard/core/blob/main/docs/specs/readme.md).
- Built in: [repository adoption](../plans/roadmap.md#repository-adoption).
