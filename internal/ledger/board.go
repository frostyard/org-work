package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const stepColumns = `plan,key,repo,brief,done,deps,kind,state,coder,provider,sha,pr,integration`

func stepQuery(assignments, recoveries, waits, pauses bool) string {
	columns, from := stepColumns, ` FROM steps`
	if assignments {
		columns += `,selection`
		from += ` LEFT JOIN assignments USING(plan,key)`
	} else {
		columns += `,NULL`
	}
	if recoveries {
		columns += `,recovery`
		from += ` LEFT JOIN recoveries USING(plan,key)`
	} else {
		columns += `,NULL`
	}
	if waits {
		columns += `,phase,details`
		from += ` LEFT JOIN queue_waits USING(plan,key)`
	} else {
		columns += `,NULL,NULL`
	}
	if pauses {
		columns += `,snapshot`
		from += ` LEFT JOIN pauses USING(plan,key)`
	} else {
		columns += `,NULL`
	}
	return `SELECT ` + columns + from
}

type scanner interface{ Scan(...any) error }

func scanStep(row scanner) (Step, error) {
	var st Step
	var deps string
	var config, selection, recovery, phase, details, snapshot *string
	err := row.Scan(&st.Plan, &st.Key, &st.Repo, &st.Brief, &st.Done, &deps, &st.Kind, &st.State, &st.Coder, &st.Provider, &st.SHA, &st.PR, &config, &selection, &recovery, &phase, &details, &snapshot)
	if err != nil {
		return Step{}, err
	}
	if err = json.Unmarshal([]byte(deps), &st.Deps); err != nil {
		return Step{}, err
	}
	if config != nil {
		if err = json.Unmarshal([]byte(*config), &st.Integration); err != nil {
			return Step{}, err
		}
	}
	if selection != nil {
		var a Assignment
		if err = json.Unmarshal([]byte(*selection), &a); err != nil {
			return Step{}, err
		}
		st.Assignment = &a
	}
	st.Blockers = []string{}
	if recovery != nil {
		var r Recovery
		if err = json.Unmarshal([]byte(*recovery), &r); err != nil {
			return Step{}, err
		}
		st.Recovery = &r
		switch r.Action {
		case "park", "safety-hold":
			if st.State != "queued" || st.Coder != nil || st.Provider != nil || st.Assignment != nil {
				return Step{}, errors.New("inconsistent parked step")
			}
			st.State = "parked"
			st.Blockers = []string{"Parked by operator"}
			if r.Action == "safety-hold" {
				st.Blockers = []string{"Operator safety hold"}
			}
		case "release", "reassign":
		default:
			return Step{}, errors.New("unknown recovery action")
		}
	}
	if phase != nil {
		if err := projectWait(&st, *phase, *details); err != nil {
			return Step{}, err
		}
	}
	if snapshot != nil {
		if err := projectPause(&st, *snapshot); err != nil {
			return Step{}, err
		}
	}
	return st, nil
}
func readStep(ctx context.Context, tx *sql.Tx, p int64, k string) (Step, error) {
	st, err := scanStep(tx.QueryRowContext(ctx, stepQuery(true, true, true, true)+` WHERE plan=? AND key=?`, p, k))
	if errors.Is(err, sql.ErrNoRows) {
		return Step{}, fmt.Errorf("unknown step %d/%s", p, k)
	}
	return st, err
}
func readLimits(ctx context.Context, tx *sql.Tx) (Limits, error) {
	var l Limits
	err := tx.QueryRowContext(ctx, `SELECT id,active,branches,human FROM limits WHERE id=1`).Scan(&l.ID, &l.Active, &l.Branches, &l.Human)
	return l, err
}

type stepID struct {
	plan int64
	key  string
}

// gates is built from one consistent snapshot. Both board reporting and the
// authoritative claim check use the same ordering and counting rules.
type gates struct {
	limits        Limits
	done          map[stepID]bool
	coding        map[string]bool
	branches      map[string]int
	human, active int
}

func newGates(l Limits) *gates {
	return &gates{limits: l, done: make(map[stepID]bool), coding: make(map[string]bool), branches: make(map[string]int)}
}
func (g *gates) add(p int64, key, repo, state string, coder *string, hasHead bool) {
	switch state {
	case "done":
		g.done[stepID{p, key}] = true
	case "queued", "parked", "assignment-held":
	case "paused":
		if hasHead {
			g.branches[repo]++
		}
	case "ci-held":
		g.branches[repo]++
	case "ready-for-human":
		g.human++
		g.branches[repo]++
	default:
		g.active++
		g.branches[repo]++
		if (state == "coding" || state == "ci-rework") && coder != nil {
			g.coding[*coder] = true
		}
	}
}
func (g *gates) blockers(st Step) []string {
	if st.State != "queued" {
		return st.Blockers
	}
	out := []string{}
	for _, k := range st.Deps {
		if !g.done[stepID{st.Plan, k}] {
			out = append(out, "Waiting for "+k)
		}
	}
	if st.Kind != "code" {
		return out
	}
	if g.human >= g.limits.Human {
		out = append(out, "Human review queue full")
	}
	if g.active >= g.limits.Active {
		out = append(out, "Active work limit")
	}
	if g.branches[st.Repo] >= g.limits.Branches {
		out = append(out, "Repository branch limit")
	}
	return out
}
func readGates(ctx context.Context, tx *sql.Tx) (*gates, error) {
	l, err := readLimits(ctx, tx)
	if err != nil {
		return nil, err
	}
	g := newGates(l)
	rows, err := tx.QueryContext(ctx, `SELECT plan,key,repo,
		CASE WHEN snapshot IS NOT NULL THEN 'paused' ELSE coalesce(phase,state) END,coder,sha IS NOT NULL
		FROM steps LEFT JOIN queue_waits USING(plan,key) LEFT JOIN pauses USING(plan,key) WHERE state!='queued'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var p int64
		var k, repo, state string
		var coder *string
		var hasHead bool
		if err = rows.Scan(&p, &k, &repo, &state, &coder, &hasHead); err != nil {
			return nil, err
		}
		g.add(p, k, repo, state, coder, hasHead)
	}
	return g, rows.Err()
}
func (s *Store) Board(ctx context.Context) (Board, error) {
	b := Board{Plans: []Plan{}, Steps: []Step{}}
	if err := s.transaction(ctx, true, func(tx *sql.Tx) error { return readBoard(ctx, tx, &b) }); err != nil {
		return Board{}, err
	}
	return b, nil
}

func readBoard(ctx context.Context, tx *sql.Tx, b *Board) error {
	l, err := readLimits(ctx, tx)
	if err != nil {
		return err
	}
	b.Limits = l
	g := newGates(l)
	plans, err := tx.QueryContext(ctx, `SELECT id,title,evidence,state,revision FROM plans ORDER BY id`)
	if err != nil {
		return err
	}
	defer plans.Close()
	for plans.Next() {
		var p Plan
		if err = plans.Scan(&p.ID, &p.Title, &p.Evidence, &p.State, &p.Revision); err != nil {
			return err
		}
		b.Plans = append(b.Plans, p)
	}
	if err = plans.Err(); err != nil {
		return err
	}
	// A mode=ro observer may open an existing ledger before any writer
	// migrates it. Detect its schema inside the same snapshot as the rows.
	var hasAssignments, hasRecoveries, hasWaits, hasPauses bool
	if err := tx.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='assignments'),
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='recoveries'),
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='queue_waits'),
		EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='pauses')`).Scan(&hasAssignments, &hasRecoveries, &hasWaits, &hasPauses); err != nil {
		return err
	}
	query := stepQuery(hasAssignments, hasRecoveries, hasWaits, hasPauses)
	rows, err := tx.QueryContext(ctx, query+` ORDER BY plan,key`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		st, err := scanStep(rows)
		if err != nil {
			return err
		}
		g.add(st.Plan, st.Key, st.Repo, st.State, st.Coder, st.SHA != nil)
		b.Steps = append(b.Steps, st)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i := range b.Steps {
		b.Steps[i].Blockers = g.blockers(b.Steps[i])
	}
	return nil
}
