package ledger

import (
	"context"
	"database/sql"
	"errors"
)

// DashboardSnapshot reads the board, policy and recent activity together. A
// nil policy means the database predates policy recording (or has no row).
type DashboardSnapshot struct {
	Board               Board
	AssignmentsRequired *bool
	Activity            []Event
}

func (s *Store) DashboardSnapshot(ctx context.Context) (DashboardSnapshot, error) {
	var snap DashboardSnapshot
	err := s.transaction(ctx, true, func(tx *sql.Tx) error {
		if err := readBoard(ctx, tx, &snap.Board); err != nil {
			return err
		}
		var hasPolicy bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='assignment_policy')`).Scan(&hasPolicy); err != nil {
			return err
		}
		if hasPolicy {
			var required bool
			err := tx.QueryRowContext(ctx, `SELECT required FROM assignment_policy WHERE id=1`).Scan(&required)
			switch {
			case err == nil:
				snap.AssignmentsRequired = &required
			case !errors.Is(err, sql.ErrNoRows):
				return err
			}
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,stamp,plan,step,action,actor,evidence FROM events ORDER BY id DESC LIMIT 24`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e Event
			if err := rows.Scan(&e.ID, &e.Stamp, &e.Plan, &e.Step, &e.Action, &e.Actor, &e.Evidence); err != nil {
				return err
			}
			snap.Activity = append(snap.Activity, e)
		}
		return rows.Err()
	})
	return snap, err
}
