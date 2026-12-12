package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
)

// The board exposes the decision. Keep the exact binding alongside it in
// both the fence and the event; never reconstruct a claim on unpause.
type pauseEvidence struct {
	Pause
	Repo       string      `json:"repo"`
	Assignment *Assignment `json:"assignment"`
	Coder      *string     `json:"coder"`
	Provider   *string     `json:"provider"`
	SHA        *string     `json:"sha"`
	PR         *string     `json:"pr"`
	Recovery   *Recovery   `json:"recovery,omitempty"`
	Hold       *Hold       `json:"hold,omitempty"`
}

func binding(st Step, event int64, reason string) pauseEvidence {
	return pauseEvidence{
		Pause: Pause{Phase: st.State, Reason: reason, Event: event},
		Repo:  st.Repo, Assignment: st.Assignment, Coder: st.Coder, Provider: st.Provider,
		SHA: st.SHA, PR: st.PR, Recovery: st.Recovery, Hold: st.Hold,
	}
}

func pausable(st Step) bool {
	switch st.State {
	case "queued", "coding", "review", "reviewed", "ci", "ci-rework":
		return st.Kind == "code" && st.Integration == nil && st.Assignment != nil
	}
	return false
}

func projectPause(st *Step, snapshot string) error {
	var saved pauseEvidence
	if err := json.Unmarshal([]byte(snapshot), &saved); err != nil {
		return err
	}
	if !pausable(*st) || saved.Event <= 0 || strings.TrimSpace(saved.Reason) == "" || !reflect.DeepEqual(saved, binding(*st, saved.Event, saved.Reason)) {
		return errors.New("inconsistent operator pause")
	}
	st.State, st.Pause = "paused", &saved.Pause
	st.Blockers = []string{"Paused by operator: " + saved.Reason}
	return nil
}

// All operator actions compare the real step watermark, including prior
// pauses. A completed pause cycle does not replace the transition receipt
// that Recover and QueueHold need (claim, selection, PR, etc.).
func operatorTransition(ctx context.Context, tx *sql.Tx, st Step, event int64) (Event, error) {
	var last Event
	err := tx.QueryRowContext(ctx, `SELECT e.id,e.action,e.actor,e.evidence FROM events e
		JOIN plans p ON p.id=e.plan WHERE e.plan=? AND e.step=? AND p.state='approved'
		AND EXISTS (SELECT 1 FROM events WHERE plan=p.id AND step IS NULL AND action='approved'
			AND actor='operator' AND evidence=p.revision AND id<e.id)
		ORDER BY e.id DESC LIMIT 1`, st.Plan, st.Key).Scan(&last.ID, &last.Action, &last.Actor, &last.Evidence)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && last.ID != event) {
		return Event{}, errors.New("expected latest step event on approved plan")
	}
	if err == nil && last.Action == "unpaused" {
		err = tx.QueryRowContext(ctx, `SELECT id,action,actor,evidence FROM events WHERE plan=? AND step=?
			AND action NOT IN ('paused','unpaused') ORDER BY id DESC LIMIT 1`, st.Plan, st.Key).
			Scan(&last.ID, &last.Action, &last.Actor, &last.Evidence)
	}
	return last, err
}

// Pause releases active capacity without changing the original phase or
// granting authority to retry, submit, publish or merge.
func (s *Store) Pause(ctx context.Context, p int64, key string, event int64, phase, sha, reason string) error {
	if event <= 0 || strings.TrimSpace(reason) == "" {
		return errors.New("positive latest step event ID and operator reason required")
	}
	return s.stepTx(ctx, p, key, func(tx *sql.Tx, st Step) error {
		if !pausable(st) || st.State != phase || (st.SHA == nil && sha != "") || (st.SHA != nil && *st.SHA != sha) {
			return errors.New("expected managed non-integrated step at exact pausable phase and head")
		}
		if _, err := operatorTransition(ctx, tx, st, event); err != nil {
			return err
		}
		if err := checkPauseHistory(ctx, tx, st, event); err != nil {
			return err
		}
		data, err := json.Marshal(binding(st, event, reason))
		if err != nil {
			return err
		}
		if err := audit(ctx, tx, p, &key, "paused", "operator", string(data)); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO pauses(plan,key,snapshot) VALUES(?,?,?)`, p, key, string(data))
		return err
	})
}

// Unpause removes only the matching fence. The underlying step and any
// prior CI-rework receipt remain untouched throughout the pause cycle.
func (s *Store) Unpause(ctx context.Context, p int64, key string, event int64, reason string) error {
	if event <= 0 || strings.TrimSpace(reason) == "" {
		return errors.New("positive latest step event ID and operator reason required")
	}
	return s.withStep(ctx, p, key, func(tx *sql.Tx, st Step) error {
		if st.Pause == nil {
			return errors.New("expected a paused step")
		}
		last, err := operatorTransition(ctx, tx, st, event)
		if err != nil {
			return err
		}
		if last.Action != "paused" || last.Actor != "operator" || last.ID != event {
			return errors.New("expected operator pause event")
		}
		if err := checkCapacity(ctx, tx, st, st.Assignment.Actor); err != nil {
			return err
		}
		st.State = st.Pause.Phase
		if err := checkPauseHistory(ctx, tx, st, event); err != nil {
			return err
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM pauses WHERE plan=? AND key=? AND snapshot=?`, p, key, last.Evidence)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n != 1 {
			return errors.New("pause does not match latest event")
		}
		data, err := json.Marshal(binding(st, event, reason))
		if err != nil {
			return err
		}
		return audit(ctx, tx, p, &key, "unpaused", "operator", string(data))
	})
}

// Verify the receipts since the current selection, not just the last action.
// A rejected patch keeps its SHA; a new submission keeps any prior PR; a
// recovered reservation starts a new selection and claim chain.
func checkPauseHistory(ctx context.Context, tx *sql.Tx, st Step, event int64) error {
	end, expected := event, event
	if st.Pause != nil {
		end, expected = event-1, st.Pause.Event
	}
	a := st.Assignment
	if err := checkIdentity(st, a.Actor, a.Provider, a.Model); err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, `SELECT id,action,actor,evidence FROM events WHERE plan=? AND step=?
		AND id >= (SELECT max(id) FROM events WHERE plan=? AND step=? AND action IN ('assigned','reassigned'))
		AND id <= ? ORDER BY id`, st.Plan, st.Key, st.Plan, st.Key, end)
	if err != nil {
		return err
	}
	defer rows.Close()
	bad := errors.New("step binding does not match managed history")
	var previous int64
	var paused, reviewOpen bool
	var hold waitEvidence
	var receipt string
	current := Step{Repo: st.Repo, Kind: st.Kind, Recovery: st.Recovery, Assignment: a}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Action, &e.Actor, &e.Evidence); err != nil {
			return err
		}
		if paused && e.Action != "unpaused" {
			return bad
		}
		switch e.Action {
		case "assigned", "reassigned":
			var selected Assignment
			if json.Unmarshal([]byte(e.Evidence), &selected) != nil || selected != *a || e.Actor != a.AssignedBy {
				return bad
			}
			current.State = "queued"
		case "claimed":
			if current.State != "queued" || e.Actor != a.Actor || e.Evidence != a.Provider {
				return bad
			}
			current.State, current.Coder, current.Provider = "coding", &a.Actor, &a.Provider
		case "submitted":
			if current.Coder == nil || e.Actor != a.Actor || !submittedHead.MatchString(e.Evidence) || equalValue(current.SHA, &e.Evidence) || current.State == "ci-held" {
				return bad
			}
			current.State, current.SHA, current.Hold = "review", &e.Evidence, nil
		case blockedAction:
			var block ReviewBlock
			if !reviewOpen || json.Unmarshal([]byte(e.Evidence), &block) != nil || !block.matches(current, e.Actor, previous) {
				return bad
			}
		case "coding", "reviewed":
			var review []string
			if !reviewOpen || json.Unmarshal([]byte(e.Evidence), &review) != nil || len(review) != 3 ||
				*current.SHA != review[1] || strings.EqualFold(e.Actor, a.Actor) || strings.EqualFold(review[0], a.Provider) ||
				strings.TrimSpace(e.Actor) == "" || strings.TrimSpace(review[0]) == "" || strings.TrimSpace(review[2]) == "" {
				return bad
			}
			current.State = e.Action
		case "pr":
			var pr []string
			if current.State != "reviewed" || e.Actor != "operator" || json.Unmarshal([]byte(e.Evidence), &pr) != nil ||
				len(pr) != 2 || *current.SHA != pr[0] || !eligiblePR(st.Repo, pr[1]) || (current.PR != nil && *current.PR != pr[1]) {
				return bad
			}
			current.State, current.PR = "ci", &pr[1]
		case "green":
			if current.State != "ci" || e.Actor != "operator" {
				return bad
			}
			current.State = "ready-for-human"
		case "hold-assignment", "hold-ci":
			phase := "assignment-held"
			if e.Action == "hold-ci" {
				phase = "ci-held"
			}
			hold = waitEvidence{}
			if e.Actor != "operator" || projectWait(&current, phase, e.Evidence) != nil || json.Unmarshal([]byte(e.Evidence), &hold) != nil || hold.PreviousEvent != previous {
				return bad
			}
			receipt = e.Evidence
		case "resume-held":
			var w waitEvidence
			if current.Hold == nil || e.Actor != "operator" || json.Unmarshal([]byte(e.Evidence), &w) != nil || w.PreviousEvent != previous {
				return bad
			}
			w.Reason, w.PreviousEvent = hold.Reason, hold.PreviousEvent
			if w != hold {
				return bad
			}
			switch current.State {
			case "assignment-held":
				current.State, current.Hold = "queued", nil
			case "ci-held":
				current.State = "ci-rework"
			default:
				return bad
			}
		case "paused", "unpaused":
			var saved pauseEvidence
			if paused != (e.Action == "unpaused") || e.Actor != "operator" || json.Unmarshal([]byte(e.Evidence), &saved) != nil || !reflect.DeepEqual(saved, binding(current, previous, saved.Reason)) {
				return bad
			}
			paused = !paused
		default:
			return bad
		}
		reviewOpen = current.State == "review" && (e.Action == "submitted" || e.Action == "unpaused")
		previous = e.ID
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if paused || previous != expected || !reflect.DeepEqual(binding(current, expected, ""), binding(st, expected, "")) {
		return bad
	}
	if st.State == "ci-rework" {
		var details string
		if err := tx.QueryRowContext(ctx, `SELECT details FROM queue_waits WHERE plan=? AND key=?`, st.Plan, st.Key).Scan(&details); err != nil {
			return err
		}
		if details != receipt {
			return bad
		}
	}
	return nil
}
