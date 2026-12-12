package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
)

// StepContext keeps the board row intact. Only the selected plan and step
// carry free-form work descriptions; other rows are compact gate facts.
type StepContext struct {
	Plan                Plan          `json:"plan"`
	Step                Step          `json:"step"`
	Approved            bool          `json:"approved"`
	AssignmentsRequired bool          `json:"assignments_required"`
	Dependencies        []Dependency  `json:"dependencies"`
	Limits              Limits        `json:"limits"`
	Capacity            Capacity      `json:"capacity"`
	Reservations        []Reservation `json:"reservations"`
	LatestEvent         int64         `json:"latest_event"`
	LatestAction        string        `json:"latest_action"`
	LatestActor         string        `json:"latest_actor"`
	Attempt             *int64        `json:"attempt"`
	ReviewBlocked       *ReviewBlock  `json:"review_blocked,omitempty"`
}

type Dependency struct {
	Key   string  `json:"key"`
	Repo  string  `json:"repo"`
	State string  `json:"state"`
	SHA   *string `json:"sha"`
	PR    *string `json:"pr"`
}

type Capacity struct {
	Active   int `json:"active"`
	Branches int `json:"branches"`
	Human    int `json:"human"`
}

type Reservation struct {
	Plan  int64  `json:"plan"`
	Key   string `json:"key"`
	State string `json:"state"`
	Actor string `json:"actor"`
}

func (s *Store) StepContext(ctx context.Context, p int64, key string) (StepContext, error) {
	c := StepContext{Dependencies: []Dependency{}, Reservations: []Reservation{}}
	err := s.transaction(ctx, true, func(tx *sql.Tx) error {
		st, err := readStep(ctx, tx, p, key)
		if err != nil {
			return err
		}
		err = tx.QueryRowContext(ctx, `SELECT id,title,evidence,state,revision,
			(SELECT required FROM assignment_policy WHERE id=1) FROM plans WHERE id=?`, p).
			Scan(&c.Plan.ID, &c.Plan.Title, &c.Plan.Evidence, &c.Plan.State, &c.Plan.Revision, &c.AssignmentsRequired)
		if err != nil {
			return err
		}
		approval, err := approvalEvent(ctx, tx, p)
		if err != nil {
			return err
		}
		c.Approved = approval > 0
		g, err := readGates(ctx, tx)
		if err != nil {
			return err
		}
		st.Blockers = g.blockers(st)
		c.Step, c.Limits = st, g.limits
		c.Capacity = Capacity{g.active, g.branches[st.Repo], g.human}
		for _, dep := range st.Deps {
			d, err := readStep(ctx, tx, p, dep)
			if err != nil {
				return err
			}
			c.Dependencies = append(c.Dependencies, Dependency{d.Key, d.Repo, d.State, d.SHA, d.PR})
		}
		last, prior, err := stepTail(ctx, tx, p, key)
		if err != nil {
			return err
		}
		c.LatestEvent, c.LatestAction, c.LatestActor = last.ID, last.Action, last.Actor
		if st.State == "review" && c.Approved {
			opening := last
			if last.Action == blockedAction {
				var b ReviewBlock
				if json.Unmarshal([]byte(last.Evidence), &b) != nil || !b.matches(st, last.Actor, prior.ID) {
					return errors.New("inconsistent blocked review")
				}
				c.ReviewBlocked = &b
				opening = prior
			} else {
				c.Attempt = &last.ID
			}
			if err := checkReviewOpening(ctx, tx, st, opening, approval); err != nil {
				return err
			}
		}
		// A queued selection reserves the dispatch identity, not capacity.
		// A pause or queue hold releases it; CI rework occupies the coder.
		rows, err := tx.QueryContext(ctx, `SELECT plan,key,coalesce(phase,state),
			CASE WHEN state='queued' THEN json_extract(selection,'$.actor') ELSE coder END
			FROM steps LEFT JOIN assignments USING(plan,key) LEFT JOIN queue_waits USING(plan,key)
			LEFT JOIN pauses USING(plan,key) WHERE snapshot IS NULL AND
			((state='queued' AND selection IS NOT NULL AND phase IS NULL) OR state='coding' OR phase='ci-rework')
			ORDER BY plan,key`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r Reservation
			if err := rows.Scan(&r.Plan, &r.Key, &r.State, &r.Actor); err != nil {
				return err
			}
			c.Reservations = append(c.Reservations, r)
		}
		return rows.Err()
	})
	if err != nil {
		return StepContext{}, err
	}
	return c, nil
}
