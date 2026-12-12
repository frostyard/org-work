package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Persist the original evidence through rework, including the precise
// selection and (for CI) the rejected head. The board exposes only Hold.
type waitEvidence struct {
	Hold
	PreviousEvent int64      `json:"previous_event"`
	Assignment    Assignment `json:"assignment"`
	SHA           string     `json:"sha,omitempty"`
	PR            string     `json:"pr,omitempty"`
}

func (w waitEvidence) matches(st Step, ci bool) bool {
	if st.Kind != "code" || st.Integration != nil || st.Assignment == nil || *st.Assignment != w.Assignment {
		return false
	}
	if !ci {
		return st.Coder == nil && st.Provider == nil && st.SHA == nil && st.PR == nil &&
			w.SHA == "" && w.PR == "" && w.FixPlan == 0 && w.FixKey == ""
	}
	return equalValue(st.Coder, &w.Assignment.Actor) && equalValue(st.Provider, &w.Assignment.Provider) &&
		submittedHead.MatchString(w.SHA) && equalValue(st.SHA, &w.SHA) && eligiblePR(st.Repo, w.PR) && equalValue(st.PR, &w.PR)
}

func projectWait(st *Step, phase, details string) error {
	var w waitEvidence
	if err := json.Unmarshal([]byte(details), &w); err != nil {
		return err
	}
	ci := phase == "ci-held" || phase == "ci-rework"
	if !((ci && st.State == "ci") || (phase == "assignment-held" && st.State == "queued")) || !w.matches(*st, ci) {
		return errors.New("inconsistent operator wait")
	}
	st.State, st.Hold = phase, &w.Hold
	if phase != "ci-rework" {
		st.Blockers = []string{"Held by operator: " + w.Reason}
	}
	return nil
}

// QueueHold suspends an unused selection or an exact CI binding. The caller
// must independently establish that the host task has stopped. Neither a fix
// landing nor a timeout automatically reactivates work.
func (s *Store) QueueHold(ctx context.Context, p int64, k string, event int64, action, reason, sha, pr string, fixPlan int64, fixKey string) error {
	if event <= 0 || strings.TrimSpace(reason) == "" {
		return errors.New("positive latest step event ID and operator reason required")
	}
	if action != "hold-ci" && (sha != "" || pr != "" || fixPlan != 0 || fixKey != "") {
		return errors.New("only hold-ci accepts a head, PR or remediation")
	}
	return s.withStep(ctx, p, k, func(tx *sql.Tx, st Step) error {
		a := st.Assignment
		if st.Kind != "code" || st.Integration != nil || a == nil {
			return errors.New("operator wait requires managed non-integrated code")
		}
		if err := checkIdentity(st, a.Actor, a.Provider, a.Model); err != nil {
			return err
		}
		var last Event
		err := tx.QueryRowContext(ctx, `SELECT e.id,e.action,e.actor,e.evidence FROM events e
			JOIN plans p ON p.id=e.plan WHERE e.plan=? AND e.step=? AND p.state='approved'
			ORDER BY e.id DESC LIMIT 1`, p, k).Scan(&last.ID, &last.Action, &last.Actor, &last.Evidence)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last.ID != event {
			return errors.New("expected latest step event on approved plan")
		}
		w := waitEvidence{Hold: Hold{reason, fixPlan, fixKey}, PreviousEvent: event, Assignment: *a, SHA: sha, PR: pr}
		var phase string
		switch action {
		case "hold-assignment":
			if st.State != "queued" || !w.matches(st, false) {
				return errors.New("expected an unused queued assignment")
			}
			phase = "assignment-held"
		case "hold-ci":
			if st.State != "ci" || !w.matches(st, true) || last.Action != "pr" || last.Actor != "operator" || last.Evidence != stringList(sha, pr) {
				return errors.New("expected exact CI head and PR binding")
			}
			phase = "ci-held"
		case "resume-held":
			if last.Actor != "operator" || !((st.State == "assignment-held" && last.Action == "hold-assignment") ||
				(st.State == "ci-held" && last.Action == "hold-ci")) {
				return errors.New("expected an operator-held step")
			}
			w.FixPlan, w.FixKey = st.Hold.FixPlan, st.Hold.FixKey
			if st.State == "ci-held" {
				w.SHA, w.PR = *st.SHA, *st.PR
			}
		default:
			return errors.New("unknown operator wait action")
		}
		if err := checkWaitHistory(ctx, tx, st, last, w); err != nil {
			return err
		}
		if w.FixPlan != 0 || w.FixKey != "" {
			var valid bool
			err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM steps s JOIN plans p ON s.plan=p.id
				WHERE s.plan=? AND s.key=? AND s.plan!=? AND s.repo=? AND s.kind='code'
				AND (CASE WHEN ? THEN p.state IN ('approved','completed') AND s.state='done' ELSE p.state='approved' END))`,
				w.FixPlan, w.FixKey, p, st.Repo, action == "resume-held").Scan(&valid)
			if err != nil {
				return err
			}
			if !valid {
				return errors.New("expected same-repo code on another approved plan, done before resume")
			}
		}
		data, err := json.Marshal(w)
		if err != nil {
			return err
		}
		if action == "resume-held" {
			if err := resumeWait(ctx, tx, st, last); err != nil {
				return err
			}
		} else {
			if _, err := tx.ExecContext(ctx, `INSERT INTO queue_waits(plan,key,phase,details) VALUES(?,?,?,?)`, p, k, phase, string(data)); err != nil {
				return err
			}
		}
		return audit(ctx, tx, p, &k, action, "operator", string(data))
	})
}

// Require the selected model as well as the actor/provider. A queued step
// reset by Recover is not a never-claimed reservation.
func checkWaitHistory(ctx context.Context, tx *sql.Tx, st Step, last Event, w waitEvidence) error {
	var selected Event
	if err := tx.QueryRowContext(ctx, `SELECT id,actor,evidence FROM events WHERE plan=? AND step=?
		AND action IN ('assigned','reassigned') ORDER BY id DESC LIMIT 1`, st.Plan, st.Key).
		Scan(&selected.ID, &selected.Actor, &selected.Evidence); err != nil {
		return err
	}
	var a Assignment
	if json.Unmarshal([]byte(selected.Evidence), &a) != nil || a != w.Assignment || selected.Actor != a.AssignedBy {
		return errors.New("assignment does not match selection event")
	}
	if w.SHA == "" {
		var used bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE plan=? AND step=?
			AND action IN ('claimed','submitted'))`, st.Plan, st.Key).Scan(&used); err != nil {
			return err
		}
		operatorWait := last.Actor == "operator" && (last.Action == "resume-held" || last.Action == "hold-assignment")
		if used || st.Recovery != nil || (last.ID != selected.ID && !operatorWait) {
			return errors.New("expected an assignment before its first claim")
		}
		return nil
	}
	var claim Event
	if err := tx.QueryRowContext(ctx, `SELECT id,actor,evidence FROM events WHERE plan=? AND step=?
		AND action='claimed' ORDER BY id DESC LIMIT 1`, st.Plan, st.Key).Scan(&claim.ID, &claim.Actor, &claim.Evidence); err != nil {
		return err
	}
	if claim.ID <= selected.ID || claim.Actor != a.Actor || claim.Evidence != a.Provider {
		return errors.New("expected a matching managed CI claim")
	}
	return nil
}

func resumeWait(ctx context.Context, tx *sql.Tx, st Step, last Event) error {
	if err := checkCapacity(ctx, tx, st, st.Assignment.Actor); err != nil {
		return err
	}
	query := `DELETE FROM queue_waits WHERE plan=? AND key=? AND details=?`
	if st.State == "ci-held" {
		query = `UPDATE queue_waits SET phase='ci-rework' WHERE plan=? AND key=? AND details=?`
	}
	res, err := tx.ExecContext(ctx, query, st.Plan, st.Key, last.Evidence)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return errors.New("hold does not match latest event")
	}
	return nil
}
