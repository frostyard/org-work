package ledger

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("empty database path")
	}
	// Do not interpret URI parameters embedded in user-supplied filenames.
	dsn := "file::memory:"
	if path != ":memory:" {
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, err
		}
		if err = os.MkdirAll(filepath.Dir(abs), 0700); err != nil {
			return nil, err
		}
		u := url.URL{Scheme: "file", Path: abs}
		dsn = u.String()
	}
	db, err := sql.Open("sqlite", dsn+"?_pragma=busy_timeout(15000)&_pragma=foreign_keys(1)&_txlock=immediate")
	if err != nil {
		return nil, err
	}
	// One connection per store suffices; inter-process exclusion is SQLite's job.
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	ctx := context.Background()
	err = s.transaction(ctx, false, func(tx *sql.Tx) error {
		// Upgrade both legacy CI-rework fences atomically with the additive
		// pauses table. CREATE IF NOT EXISTS alone leaves the old triggers live.
		var hasPauses bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='pauses')`).Scan(&hasPauses); err != nil {
			return err
		}
		if !hasPauses {
			if _, err := tx.ExecContext(ctx, `DROP TRIGGER IF EXISTS wait_event; DROP TRIGGER IF EXISTS wait_busy`); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, schema)
		return err
	})
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) transaction(ctx context.Context, readOnly bool, f func(*sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: readOnly})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = f(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func audit(ctx context.Context, tx *sql.Tx, p int64, k *string, action, actor, evidence string) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO events(stamp,plan,step,action,actor,evidence) VALUES(?,?,?,?,?,?)`, time.Now().UTC().Format(time.RFC3339Nano), p, k, action, actor, evidence)
	return err
}
func (s *Store) Propose(ctx context.Context, actor, title, evidence string) (int64, error) {
	if strings.TrimSpace(title) == "" || strings.TrimSpace(evidence) == "" || strings.TrimSpace(actor) == "" {
		return 0, errors.New("title, evidence and actor are required")
	}
	var id int64
	err := s.transaction(ctx, false, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `INSERT INTO plans(title,evidence,state) VALUES(?,?,'proposed')`, title, evidence)
		if err != nil {
			return err
		}
		id, err = res.LastInsertId()
		if err != nil {
			return err
		}
		return audit(ctx, tx, id, nil, "proposed", actor, evidence)
	})
	if err != nil {
		return 0, err
	}
	return id, nil
}
func advancePlan(ctx context.Context, tx *sql.Tx, id int64, from, to string, revision *string) error {
	res, err := tx.ExecContext(ctx, `UPDATE plans SET state=?, revision=? WHERE id=? AND state=?`, to, revision, id, from)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return fmt.Errorf("plan %d must be %s", id, from)
	}
	return nil
}
func (s *Store) AcceptBatch(ctx context.Context, plans []int64) error {
	if len(plans) == 0 {
		return errors.New("no plans to accept")
	}
	return s.transaction(ctx, false, func(tx *sql.Tx) error {
		for _, p := range plans {
			if err := advancePlan(ctx, tx, p, "proposed", "accepted", nil); err != nil {
				return err
			}
			if err := audit(ctx, tx, p, nil, "accepted", "operator", ""); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) ApproveBatch(ctx context.Context, approvals []Approval) error {
	if len(approvals) == 0 {
		return errors.New("no approvals")
	}
	// Validate immutable input before taking a write lock. All state checks and
	// writes across the entire batch are made under the same transaction.
	parsed := make([][]Step, len(approvals))
	for i, a := range approvals {
		steps, err := parseApproval(a)
		if err != nil {
			return fmt.Errorf("plan %d: %w", a.Plan, err)
		}
		parsed[i] = steps
	}
	return s.transaction(ctx, false, func(tx *sql.Tx) error {
		for i, a := range approvals {
			if err := advancePlan(ctx, tx, a.Plan, "accepted", "approved", &a.Revision); err != nil {
				return err
			}
			for _, st := range parsed[i] {
				deps := st.Deps
				if deps == nil {
					deps = []string{}
				}
				d, err := json.Marshal(deps)
				if err != nil {
					return err
				}
				var integration *string
				if st.Integration != nil {
					data, err := json.Marshal(st.Integration)
					if err != nil {
						return err
					}
					v := string(data)
					integration = &v
				}
				if _, err := tx.ExecContext(ctx, `INSERT INTO steps(plan,key,repo,brief,done,deps,kind,state,integration) VALUES(?,?,?,?,?,?,?,'queued',?)`, a.Plan, st.Key, st.Repo, st.Brief, st.Done, string(d), st.Kind, integration); err != nil {
					return err
				}
			}
			if err := audit(ctx, tx, a.Plan, nil, "approved", "operator", a.Revision); err != nil {
				return err
			}
		}
		return nil
	})
}
func (s *Store) SetLimits(ctx context.Context, active, branches, human int) error {
	if active < 1 || branches < 1 || human < 1 {
		return errors.New("limits must be positive")
	}
	_, err := s.db.ExecContext(ctx, `UPDATE limits SET active=?, branches=?, human=? WHERE id=1`, active, branches, human)
	return err
}
func (s *Store) History(ctx context.Context, p int64) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,stamp,plan,step,action,actor,evidence FROM events WHERE plan=? ORDER BY id`, p)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.Stamp, &e.Plan, &e.Step, &e.Action, &e.Actor, &e.Evidence); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
