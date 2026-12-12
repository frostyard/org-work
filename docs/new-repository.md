# Maintainer checklist

Use this checklist for changes to [org-work](../README.md). The filename is
retained for links from the repository baseline. These are checks to perform,
not assertions about hosted settings or installed services.

## Before changing a contract

- [ ] Identify the entry point and tests in the [implementation map](implementation-interfaces.md). Compare the [original porting baseline](PORTING.md) with the [current specs](README.md#specifications). Keep the baseline unchanged.
- [ ] Document a new architectural decision in the next numbered ADR. Update the living design, contract, [roadmap](plans/roadmap.md) and index together. Check reverse links, especially design-to-ADR links.
- [ ] For schema changes exercise existing ledgers, read-only observers, writer upgrades and recovery after restart. For new authority check both allowed and denied MCP calls. Test stale and duplicate operations, not just the successful path.

## Verify from the module root

Use the Go version in [go.mod](../go.mod), a Unix host for the broker, Node 24+
for the TypeScript fixtures, Python 3 and Make. Use disposable data, fake
GitHub responses and a simulated Pine host. No production service is needed.

- [ ] Run `make verify` to build all commands and run repository, Go, Node and Python checks. For a focused rerun see the test commands in the relevant [spec](README.md#specifications).

- [ ] For concurrency or transport changes also run `go test -race ./internal/ledger ./cmd/org-work-broker` on a supported toolchain. For UI changes use the [loopback demo](dashboard.md#disposable-browser-demo).
- [ ] Check the diff for private evidence, paths, real rosters, generated binaries, ledger files and sidecars, sockets, cursors, or host configuration. Keep examples synthetic. Verify embedded asset provenance when changing the frontend.
- [ ] Review [risk paths](../.github/risk-paths.json), applicable [org policies](org-adrs.md) and the [PR checklist](../.github/pull_request_template.md). Record blocking corrections with a guard as described in the [corrections guide](../.memory/README.md).

## Repository administration

- [ ] Check that `risk:high` and `level:L1` through `level:L4` exist and that the triage workflow can apply them.
- [ ] Confirm default-branch rules require PRs and the intended `verify` check, restrict deletion and force pushes, and match the maintainers' review policy.
- [ ] Confirm the private reporting route in [SECURITY.md](../SECURITY.md) is usable. Review workflow permissions, action pins and dependency updates when changing CI.

Adopting this repository does not approve a plan, enable a broker, install a
Pine source or grant GitHub access. Keep those decisions separate.
