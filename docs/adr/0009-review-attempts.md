# 0009 — Separate unavailable evidence from a review verdict

Date: 2026-12-12

Status: Proposed

## Context

A reviewer can finish without enough evidence either to accept or reject a change. A task's exit status is not a review. A commit may stay unchanged while a new attempt becomes possible. A board snapshot alone cannot distinguish those attempts.

## Decision

Use the latest opening event ID for the step, together with the submitted SHA. Expose the current opening through a scoped read in the same transaction as its gates and dependencies. Allow an independent reviewer to close it with an explicit description of missing evidence instead of a verdict. Keep the existing steps projection for compatibility. Never grant recovery authority with a review endpoint.

## Consequences

The host must inspect the opening before dispatch. A block leaves the review pending, consuming capacity until an eligible operator transition. A managed, non-integrated review can be paused and later resumed with a new opening. Other modes require a different submission; a host without a supported recovery path should not request a block on unchanged work. Old verdict writers cannot change previously blocked heads. Keep the existing immutable approval and exact-head CI and human merge requirements.

See [head-bound evidence](0005-head-bound-evidence.md), [receipt format](../specs/tracker.md#review-receipts), [worker protocol](../specs/workers.md#scoped-reads-and-review-attempts) and [tests](../../internal/ledger/reviews_test.go).
