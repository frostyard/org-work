# Spec: Handoff projection, delivery and receipt

The Go reader emits outstanding work. The optional Pine source and Python
receiver handle notification and revalidation. No event authorizes a ledger
transition.

## Interface

`org-work-hints --db ABSOLUTE_PATH` requires an existing nonempty regular file.
Open read-only and query-only. On success emit a JSON array in numeric plan,
then binary step-key order, or `[]`. An unreadable snapshot must fail, not
return an empty success.

```json
[
  {"kind":"review-needed","plan":1,"step":"build","sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
  {"kind":"human-ready","plan":2,"step":"ship","sha":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","pr":"https://github.com/example/lib/pull/7"}
]
```

1. Include only `code` rows of `approved` plans. Map `review` to `review-needed` without `pr`, even when already bound. Map `ready-for-human` to `human-ready` with a required bound `pr`.
2. Skip invalid candidates: require a positive integer plan, a nonempty `[A-Za-z0-9_.-]+` key, a 40-character lowercase hex SHA and a lowercase `owner/name` repository without `.` or `..` components. Any non-null PR must match `https://github.com/OWNER/REPO/pull/N` with the assigned repo (case-insensitive) and positive decimal number without leading zeros.
3. Source options: absolute `reader` and `database` paths and optional `every` matching `[1-9][0-9]{0,4}[smh]` (default `1m`). The source runs the configured reader with `--db`, 15-second timeout and 512 KiB output limit. It accepts at most 1,024 rows, positive safe-integer plan IDs, keys of at most 256 characters and PR URLs of at most 512 characters with numbers in positive signed 64-bit range.

## Delivery rules

- Validate the full array before emission. Collapse identical rows for one `(plan,step)`; conflicting duplicates, extra fields, malformed data, nonzero exit or truncated output fail the poll without replacing receipts. Do not relay reader diagnostics in events.
- Emit the kind as topic and the validated row as payload. Key receipts by `plan:step`; compare kind, SHA and PR. Emit new or changed hints immediately on a successful poll. Repeat unchanged review hints on the first successful scan after source restart and after one hour. Repeat unchanged human-ready hints after 24 hours, not just on restart.
- Checkpoint after emission. A complete successful scan drops receipts for rows no longer present. A crash can replay a previously emitted hint.
- `python3 pine/receiver.py --reader PATH --db PATH` reads one payload of at most 8,192 bytes on stdin. Match against a fresh projection with an integer plan ID. Print the matching row or `null`; read/parse failures are errors. Neither failure nor `null` permits action. A match cannot bypass the [current-head review check](tracker.md).

## Optional label helper

[Label reconciliation](../../pine/label_ready.py) is separate from the source.
It takes trusted absolute `--db` and `--gh` paths and one or more `--repo OWNER/NAME`
allowlist entries. A `human-ready` hint can confirm or add `ready-for-human`,
not remove it. An explicit `--poll ABSOLUTE_CURSOR` pass can also remove a stale
label. It scans at most 32 ledger rows per page and attempts at most three
eligible targets per pass. The cursor is local state, not an event receipt.

Require a unique code-step binding and an open same-repository PR. Do not
change labels on integrated steps or branches reserved for integration. Check
the exact head against current readiness. Recheck the PR and ledger before
and after a mutation. A failed confirmation is not evidence of readiness.
GitHub label updates are not atomic with head changes. No mode merges or
writes ledger state.

## Verification and references

- From the root: `go test ./cmd/org-work-hints`, `node --test pine/*.test.*` (Node 24+, Go and Python 3), and `(cd pine && python3 -m unittest test_label_ready)`. Test malformed snapshots, reminder timing, restart, stale head rejection and label races. The host is simulated; the end-to-end fixture uses the Go CLI and a temporary database.
- Rationale: [ADR-0007](../adr/0007-snapshot-handoffs.md).
- Context: [handoff design](../design/handoffs.md), [phase 4](../plans/roadmap.md#phase-4).
