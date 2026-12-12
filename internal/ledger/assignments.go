package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// RequireAssignments turns off unassigned starts for this database. Already
// claimed legacy work keeps its original coder/provider binding; the ledger
// cannot infer a model retroactively. Reopening the store never resets policy.
func (s *Store) RequireAssignments(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, `UPDATE assignment_policy SET required=1 WHERE id=1`)
	return err
}

// eligibleCoder checks readiness at the moment of selection or claim. An
// assignment is not a capacity reservation: claim must check all gates again.
func eligibleCoder(ctx context.Context, tx *sql.Tx, st Step, actor string) error {
	var approved bool
	if err := tx.QueryRowContext(ctx, `SELECT state='approved' FROM plans WHERE id=?`, st.Plan).Scan(&approved); err != nil {
		return err
	}
	if !approved || st.State != "queued" || st.Kind != "code" {
		return errors.New("expected an approved queued code step")
	}
	if st.Recovery != nil {
		if err := st.Recovery.checkActor(actor); err != nil {
			return err
		}
	}
	return checkCapacity(ctx, tx, st, actor)
}

func checkCapacity(ctx context.Context, tx *sql.Tx, st Step, actor string) error {
	g, err := readGates(ctx, tx)
	if err != nil {
		return err
	}
	// Apply the same start gates on resume. A held PR or paused head
	// already owns a branch, even before its first PR observation.
	if st.State == "ci-held" || (st.Pause != nil && st.SHA != nil) {
		g.branches[st.Repo]--
	}
	st.State = "queued"
	if reasons := g.blockers(st); len(reasons) > 0 {
		return errors.New(strings.Join(reasons, "; "))
	}
	if st.Pause != nil {
		switch st.Pause.Phase {
		case "queued", "coding", "ci-rework":
			// A selection does not charge a slot, but don't restore a coder
			// over a new dispatch awaiting its claim. Our own row is paused.
			var selected bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM steps
				JOIN assignments USING(plan,key) LEFT JOIN queue_waits USING(plan,key)
				LEFT JOIN pauses USING(plan,key) WHERE state='queued' AND phase IS NULL
				AND snapshot IS NULL AND json_extract(selection,'$.actor')=?)`, actor).Scan(&selected); err != nil {
				return err
			}
			if selected {
				return errors.New("actor assigned to another queued step")
			}
		default:
			return nil // review, reviewed and CI do not reserve the coder
		}
	}
	if g.coding[actor] {
		return errors.New("actor already coding another step")
	}
	return nil
}

// Assign records an orchestrator selection without starting work. stepTx takes
// the same SQLite immediate write lock used for claim and submission.
func (s *Store) Assign(ctx context.Context, p int64, k, by, actor, provider, model, reason string, replace bool) error {
	if strings.TrimSpace(by) == "" || strings.TrimSpace(actor) == "" || strings.TrimSpace(provider) == "" || strings.TrimSpace(reason) == "" {
		return errors.New("assigner, actor, provider and reason required")
	}
	if suffix, ok := strings.CutPrefix(model, provider+"/"); !ok || strings.TrimSpace(suffix) == "" || strings.Contains(provider, "/") {
		return errors.New("model must be provider-qualified (provider/model)")
	}
	a := Assignment{Actor: actor, Provider: provider, Model: model, Reason: reason, AssignedBy: by}
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if err := eligibleCoder(ctx, tx, st, actor); err != nil {
			return err
		}
		action := "assigned"
		if st.Assignment != nil {
			if *st.Assignment == a {
				return nil
			}
			if !replace {
				return errors.New("step already assigned; replacement must be explicit")
			}
			action = "reassigned"
		}
		data, err := json.Marshal(a)
		if err != nil {
			return err
		}
		selection := string(data)
		if _, err := tx.ExecContext(ctx, `INSERT INTO assignments(plan,key,selection) VALUES(?,?,?) ON CONFLICT(plan,key) DO UPDATE SET selection=excluded.selection`, p, k, selection); err != nil {
			return err
		}
		return audit(ctx, tx, p, &k, action, by, selection)
	})
}

func checkIdentity(st Step, actor, provider, model string) error {
	if st.Recovery != nil {
		if st.Assignment == nil {
			return errors.New("recovered step requires a fresh assignment")
		}
		if err := st.Recovery.checkActor(actor); err != nil {
			return err
		}
	}
	if a := st.Assignment; a != nil && (a.Actor != actor || a.Provider != provider || a.Model != model) {
		return errors.New("actor, provider and model must match the selected assignment")
	}
	return nil
}
