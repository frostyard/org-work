---
name: verify-workflow
description: Verify an org-work state transition or handoff, including failure and recovery. Use for changes to ledger, MCP, broker, coordinator or notification semantics.
---

# Verify a workflow change

1. Find the entry point in the [implementation map](../../../docs/implementation-interfaces.md). State the permitted actor, initial row, expected result and audit event. Check the [contracts](../../../docs/README.md#specifications).
2. Reproduce the transition in a temporary private ledger. Use synthetic repository names, fake checks and disposable sockets. Include a stale head, wrong role or missing prerequisite as appropriate. Assert both the error and the absence of a partial write.
3. Reopen the ledger. Verify that a new client can identify the next action without replaying a transcript. For GitHub reconciliation, simulate a remote success followed by local interruption, then prove the retry does not duplicate the remote write.
4. Run `make verify`. For concurrency changes run the targeted race check in [AGENTS.md](../../../AGENTS.md). Use `make ci BASE=origin/main` when a base ref is available. Document the changed contract and link its tests.

Do not use a developer's default database or live GitHub account as test data. A successful label or a passing fixture is not evidence of an actual human merge.
