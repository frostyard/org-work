package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// Same syntax as the orchestrator roster. Membership and the model binding are
// checked there at selection, never inferred or granted by a recovery request.
var recoveryTarget = regexp.MustCompile(`^implementer-[a-z0-9][a-z0-9_-]{0,18}$`)

func (r Recovery) checkActor(actor string) error {
	if r.Action == "park" || r.Action == "safety-hold" {
		return errors.New("step is parked")
	}
	for _, retired := range r.Retired {
		if strings.EqualFold(actor, retired) {
			return errors.New("actor retired from this step")
		}
	}
	if r.Action == "reassign" && actor != r.Preferred {
		return errors.New("actor must match the requested reassignment")
	}
	return nil
}

// Recover stops a managed claim before its first submission. A release or
// reassignment only reopens selection; neither reserves capacity nor claims.
func (s *Store) Recover(ctx context.Context, plan int64, key string, expectedEvent int64, action, reason, target string) error {
	if expectedEvent <= 0 || strings.TrimSpace(reason) == "" {
		return errors.New("positive latest step event ID and operator reason required")
	}
	var event string
	switch action {
	case "park":
		event = "parked"
	case "safety-hold":
		event = "safety-held"
	case "release":
		event = "released"
	case "reassign":
		event = "reassignment-requested"
		if !recoveryTarget.MatchString(target) {
			return errors.New("reassignment requires a valid implementer target")
		}
	default:
		return errors.New("unknown recovery action")
	}
	if action != "reassign" && target != "" {
		return errors.New("only reassignment takes a target")
	}

	return s.stepTx(ctx, plan, key, func(tx *sql.Tx, st Step) error {
		if st.Kind != "code" || st.Integration != nil || st.SHA != nil || st.PR != nil {
			return errors.New("recovery requires non-integrated code without a SHA or PR")
		}
		// Use the latest step event, not the plan watermark or merely the
		// current state: a second claim/park cycle must invalidate stale forms.
		var last Event
		err := tx.QueryRowContext(ctx, `SELECT id,action,actor,evidence FROM events
			WHERE plan=? AND step=? ORDER BY id DESC LIMIT 1`, plan, key).
			Scan(&last.ID, &last.Action, &last.Actor, &last.Evidence)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if last.ID != expectedEvent {
			return errors.New("expected event is not the latest step event")
		}
		var eligible bool
		if err := tx.QueryRowContext(ctx, `SELECT state='approved' AND NOT EXISTS
			(SELECT 1 FROM events WHERE plan=plans.id AND step=? AND action='submitted')
			FROM plans WHERE id=?`, key, plan).Scan(&eligible); err != nil {
			return err
		}
		if !eligible {
			return errors.New("recovery requires approved work before its first submission")
		}

		r := Recovery{Action: action, Reason: reason, Preferred: target}
		if st.Recovery != nil {
			r.Retired = st.Recovery.Retired
		}
		switch st.State {
		case "coding":
			a := st.Assignment
			if a == nil || !equalValue(st.Coder, &a.Actor) || !equalValue(st.Provider, &a.Provider) ||
				last.Action != "claimed" || last.Actor != a.Actor || last.Evidence != a.Provider {
				return errors.New("recovery requires a matching managed claim")
			}
			r.Previous = *a
			r.Retired = append(r.Retired, a.Actor)
		case "parked":
			if st.Recovery.Action != "park" || last.Action != "parked" || last.Actor != "operator" ||
				(action != "release" && action != "reassign") {
				return errors.New("only a normal park can be released or reassigned")
			}
			r.Previous = st.Recovery.Previous
		default:
			return errors.New("expected a managed claim or normal park")
		}
		if action == "reassign" {
			if err := r.checkActor(target); err != nil {
				return err
			}
		}
		data, err := json.Marshal(struct {
			Recovery
			PreviousEvent int64 `json:"previous_event"`
		}{r, expectedEvent})
		if err != nil {
			return err
		}
		if st.State == "coding" {
			if _, err := tx.ExecContext(ctx, `UPDATE steps SET state='queued',coder=NULL,provider=NULL WHERE plan=? AND key=?`, plan, key); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM assignments WHERE plan=? AND key=?`, plan, key); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO recoveries(plan,key,recovery) VALUES(?,?,?)
			ON CONFLICT(plan,key) DO UPDATE SET recovery=excluded.recovery`, plan, key, string(data)); err != nil {
			return err
		}
		return audit(ctx, tx, plan, &key, event, "operator", string(data))
	})
}
