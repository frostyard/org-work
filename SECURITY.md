# Security policy

## Supported versions

Only the current `main` branch receives fixes. There are no supported release branches yet.

## Reporting a vulnerability

Contact a Frostyard organization owner or a repository administrator privately. If GitHub offers **Report a vulnerability** on the [Security tab](https://github.com/frostyard/org-work/security), that is also a private reporting route. Do not put vulnerability details or live evidence in public issues or pull requests.

Include the affected commit, operating system, role, impact and a minimal reproduction using a synthetic ledger. Never send credentials, access tokens, signed URLs, live ledgers or unredacted logs. If a credential was exposed, revoke it through its provider before sharing a report.

## Deployment boundaries

- Treat the ledger and its backups as sensitive. Use a private directory and restrict operator access. A role-scoped server does not protect a ledger from direct filesystem writes. Unix socket access conveys that endpoint's capabilities.
- The dashboard is an anonymous HTTP reader, not an authenticated operator console. Its default listener is `0.0.0.0:8080`; pass `--addr 127.0.0.1:8080` for a local-only view.
- The coordinator and optional label helper can change GitHub state. Use a deployment-controlled identity, an explicit repository scope and a trusted executable. The hint reader needs no GitHub credentials.
- Inspect the exact revision and corresponding manifest before approval. The operator CLI validates their shape locally; it does not fetch and compare the Markdown.
