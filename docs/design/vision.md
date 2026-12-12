# Product vision

Status: Draft

## Who it serves

A maintainer coordinating changes across repositories needs to know what was
approved, which steps can start, and which pull requests still need a human.
Implementers and independent reviewers need to recover that same context
without relying on a particular conversation or agent host.

## What they should be able to do

Consider a library change followed by a manual release and a consumer update.
The maintainer should be able to accept the idea without starting work, then
approve a specific revision and all three steps together. The consumer should
remain blocked until someone records the release evidence. If the library
patch changes, a reviewer should see the new head rather than inherit a pass
for the previous one. A fresh process should be able to explain each wait.

## Scope

Org-work tracks authorization, dependencies, worker bindings, review and
delivery evidence. A dashboard and notifications offer other views of the
same work. People decide what to approve, verify manual steps and merge.
The host supplies models, checkouts, access controls and any scheduling.
Org-work does not execute briefs, authenticate people from actor names or
judge whether a manifest captures the intent of a plan.

## References

- Example: [library, release and consumer manifest](../../examples/contract.json).
- Rationale: [ADR-0004](../adr/0004-transactional-ledger.md), [ADR-0005](../adr/0005-head-bound-evidence.md).
- Design and contracts: [tracker](tracker.md), [tracker spec](../specs/tracker.md), [coordinator spec](../specs/coordinator.md).
- Built in: [roadmap, phases 1–2](../plans/roadmap.md#phase-1).
