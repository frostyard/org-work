package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	blockedAction = "review-blocked"
	// Bound new structured evidence in bytes, before JSON escaping. Never
	// truncate a check result, an identity, or an idempotency comparison.
	blockTextLimit     = 4096
	blockIdentityLimit = 256
)

// ReviewBlock is evidence, never a verdict. The event carries plan, key and
// reviewer actor. Its attempt is the immediately preceding *step* event ID.
type ReviewBlock struct {
	Provider  string `json:"provider"`
	SHA       string `json:"sha"`
	Attempt   int64  `json:"attempt"`
	Reason    string `json:"reason"`
	Missing   string `json:"missing"`
	Completed string `json:"completed"`
	Requires  string `json:"requires"`
}

// JSON would silently replace malformed UTF-8, making different requests
// indistinguishable from each other on replay.
func reviewText(s string) bool {
	return utf8.ValidString(s) && !strings.ContainsRune(s, 0) && strings.TrimSpace(s) != ""
}

func (b ReviewBlock) valid() bool {
	for _, field := range []string{b.Reason, b.Missing, b.Completed, b.Requires} {
		if len(field) > blockTextLimit || !reviewText(field) {
			return false
		}
	}
	return b.Attempt > 0 && submittedHead.MatchString(b.SHA) && len(b.Provider) <= blockIdentityLimit && reviewText(b.Provider)
}

// UnmarshalJSON rejects ambiguous receipts in both context reads and pause
// history. Allow for six-byte JSON escapes plus keys, SHA and attempt.
func (b *ReviewBlock) UnmarshalJSON(data []byte) error {
	if len(data) > 6*(4*blockTextLimit+blockIdentityLimit)+1024 || !utf8.Valid(data) {
		return errors.New("invalid blocked review encoding")
	}
	if _, err := object(data, "provider", "sha", "attempt", "reason", "missing", "completed", "requires"); err != nil {
		return err
	}
	type receipt ReviewBlock
	var decoded receipt
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	if !ReviewBlock(decoded).valid() {
		return errors.New("invalid blocked review evidence")
	}
	*b = ReviewBlock(decoded)
	return nil
}

func independent(st Step, actor, provider string) bool {
	return st.Coder != nil && st.Provider != nil && reviewText(actor) && reviewText(provider) &&
		!strings.EqualFold(strings.TrimSpace(*st.Coder), strings.TrimSpace(actor)) &&
		!strings.EqualFold(strings.TrimSpace(*st.Provider), strings.TrimSpace(provider))
}

func (b ReviewBlock) matches(st Step, actor string, attempt int64) bool {
	return len(actor) <= blockIdentityLimit && b.valid() && b.Attempt == attempt && equalValue(st.SHA, &b.SHA) && independent(st, actor, b.Provider)
}

// Never fall back to an older approval if the latest receipt is inconsistent.
func approvalEvent(ctx context.Context, tx *sql.Tx, plan int64) (int64, error) {
	var id int64
	var revision string
	err := tx.QueryRowContext(ctx, `SELECT e.id,p.revision FROM plans p JOIN events e ON e.id=(
		SELECT max(id) FROM events WHERE plan=p.id AND step IS NULL AND action='approved')
		WHERE p.id=? AND p.state='approved' AND e.actor='operator' AND e.evidence=p.revision`, plan).Scan(&id, &revision)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !validRevision.MatchString(revision)) {
		return 0, nil
	}
	return id, err
}

// Use the same chain for dispatch, new outcomes and idempotent replies.
// Assignment policy is not retroactive: an original unmanaged claim is valid.
func checkReviewOpening(ctx context.Context, tx *sql.Tx, st Step, e Event, approval int64) error {
	bad := errors.New("review requires matching approval, claim and opening receipts")
	if approval <= 0 || st.Kind != "code" || st.SHA == nil || !submittedHead.MatchString(*st.SHA) ||
		st.Coder == nil || st.Provider == nil || !reviewText(*st.Coder) || !reviewText(*st.Provider) {
		return bad
	}
	var claim Event
	err := tx.QueryRowContext(ctx, `SELECT id,actor,evidence FROM events WHERE plan=? AND step=?
		AND action='claimed' ORDER BY id DESC LIMIT 1`, st.Plan, st.Key).Scan(&claim.ID, &claim.Actor, &claim.Evidence)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if claim.ID <= approval || claim.ID >= e.ID || claim.Actor != *st.Coder || claim.Evidence != *st.Provider {
		return bad
	}
	var selected Event
	err = tx.QueryRowContext(ctx, `SELECT id,actor,evidence FROM events WHERE plan=? AND step=?
		AND action IN ('assigned','reassigned') ORDER BY id DESC LIMIT 1`, st.Plan, st.Key).
		Scan(&selected.ID, &selected.Actor, &selected.Evidence)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if a := st.Assignment; a != nil {
		var receipt Assignment
		if selected.ID <= approval || selected.ID >= claim.ID || selected.Actor != a.AssignedBy ||
			json.Unmarshal([]byte(selected.Evidence), &receipt) != nil || receipt != *a ||
			checkIdentity(st, claim.Actor, claim.Evidence, a.Model) != nil {
			return bad
		}
	} else if err == nil || st.Recovery != nil {
		return bad
	}
	switch e.Action {
	case "submitted":
		if e.Actor == claim.Actor && e.Evidence == *st.SHA {
			return nil
		}
	case "unpaused":
		// A matching snapshot alone is not proof of a real pause. Replay
		// through this opening (not through a possible retry receipt).
		st.State = "review"
		var saved pauseEvidence
		if pausable(st) && json.Unmarshal([]byte(e.Evidence), &saved) == nil && strings.TrimSpace(saved.Reason) != "" {
			return checkPauseHistory(ctx, tx, st, e.ID)
		}
	}
	return bad
}

// Read at most the latest receipt and its immediate predecessor. A pristine
// queued step has no event yet. Never skip intervening pauses or outcomes.
func stepTail(ctx context.Context, tx *sql.Tx, p int64, key string) (last, prior Event, err error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,action,actor,evidence FROM events WHERE plan=? AND step=? ORDER BY id DESC LIMIT 2`, p, key)
	if err != nil {
		return last, prior, err
	}
	defer rows.Close()
	for _, dst := range []*Event{&last, &prior} {
		if !rows.Next() {
			break
		}
		if err := rows.Scan(&dst.ID, &dst.Action, &dst.Actor, &dst.Evidence); err != nil {
			return last, prior, err
		}
	}
	return last, prior, rows.Err()
}

func (s *Store) Review(ctx context.Context, p int64, k, actor, provider, sha string, passed bool, notes string) error {
	return s.verdict(ctx, p, k, actor, provider, sha, 0, passed, notes)
}

func (s *Store) ReviewAt(ctx context.Context, p int64, k, actor, provider, sha string, attempt int64, passed bool, notes string) error {
	if attempt <= 0 {
		return errors.New("positive review attempt required")
	}
	return s.verdict(ctx, p, k, actor, provider, sha, attempt, passed, notes)
}

func (s *Store) verdict(ctx context.Context, p int64, k, actor, provider, sha string, attempt int64, passed bool, notes string) error {
	if !reviewText(notes) {
		return errors.New("nonblank UTF-8 review notes required")
	}
	action := "coding"
	if passed {
		action = "reviewed"
	}
	return s.recordReview(ctx, p, k, actor, provider, sha, attempt, action, stringList(provider, sha, notes))
}

func (s *Store) ReviewBlocked(ctx context.Context, p int64, k, actor, provider, sha string, attempt int64, reason, missing, completed, requires string) error {
	b := ReviewBlock{provider, sha, attempt, reason, missing, completed, requires}
	if len(actor) > blockIdentityLimit || !b.valid() {
		return errors.New("exact head, positive attempt, identities up to 256 bytes and nonblank UTF-8 reason, missing, completed and requires up to 4096 bytes each required")
	}
	data, err := json.Marshal(b)
	if err != nil {
		return err
	}
	return s.recordReview(ctx, p, k, actor, provider, sha, attempt, blockedAction, string(data))
}

func (s *Store) recordReview(ctx context.Context, p int64, k, actor, provider, sha string, attempt int64, action, evidence string) error {
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if !equalValue(st.SHA, &sha) || !independent(st, actor, provider) {
			return errors.New("review requires the exact head and an independent actor and provider")
		}
		last, prior, err := stepTail(ctx, tx, p, k)
		if err != nil {
			return err
		}
		opening := last
		replay := last.Action == action && last.Actor == actor && last.Evidence == evidence
		if replay {
			opening = prior
		}
		state := "review"
		if replay && action != blockedAction {
			state = action
		}
		if st.State != state || (attempt != 0 && attempt != opening.ID) {
			return errors.New("stale or conflicting review attempt")
		}
		approval, err := approvalEvent(ctx, tx, p)
		if err != nil {
			return err
		}
		if err := checkReviewOpening(ctx, tx, st, opening, approval); err != nil {
			return err
		}
		if attempt == 0 {
			// Without a receipt ID we cannot distinguish a retry from a
			// duplicate wake. Keep the legacy single-use contract.
			if replay {
				return errors.New("review already recorded; explicit attempt required for replay")
			}
			// A -> B -> A must not resurrect a legacy write for blocked A.
			var blocked bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE plan=? AND step=?
				AND action='review-blocked' AND json_extract(evidence,'$.sha')=?)`, p, k, sha).Scan(&blocked)
			if err != nil {
				return err
			}
			if blocked {
				return errors.New("explicit review attempt required for a previously blocked head")
			}
		}
		if replay {
			return nil
		}
		// Audit first, in the same transaction: the legacy-writer fence on
		// steps requires the new verdict receipt for previously blocked heads.
		if err := audit(ctx, tx, p, &k, action, actor, evidence); err != nil {
			return err
		}
		if action != blockedAction {
			_, err = tx.ExecContext(ctx, `UPDATE steps SET state=? WHERE plan=? AND key=?`, action, p, k)
		}
		return err
	})
}
