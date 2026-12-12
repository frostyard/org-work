package ledger

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

var submittedHead = regexp.MustCompile(`^[0-9a-f]{40}$`)
var pullRequestURL = regexp.MustCompile(`^[a-zA-Z]+://[a-zA-Z.]+/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/[a-zA-Z]+/[1-9][0-9]*$`)

func eligiblePR(repo, url string) bool {
	return pullRequestURL.MatchString(url) && strings.HasPrefix(strings.ToLower(url), "https://github.com/"+repo+"/pull/")
}
func equalValue(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}
func (s *Store) stepTx(ctx context.Context, p int64, k string, f func(*sql.Tx, Step) error) error {
	return s.withStep(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if st.Pause != nil {
			return errors.New("step paused by operator")
		}
		if st.State == "assignment-held" || st.State == "ci-held" {
			return errors.New("step held by operator")
		}
		return f(tx, st)
	})
}
func (s *Store) withStep(ctx context.Context, p int64, k string, f func(*sql.Tx, Step) error) error {
	return s.transaction(ctx, false, func(tx *sql.Tx) error {
		st, err := readStep(ctx, tx, p, k)
		if err != nil {
			return err
		}
		return f(tx, st)
	})
}
func (s *Store) Claim(ctx context.Context, p int64, k, actor, provider string) (Step, error) {
	return s.ClaimWithModel(ctx, p, k, actor, provider, "")
}
func (s *Store) ClaimWithModel(ctx context.Context, p int64, k, actor, provider, model string) (Step, error) {
	if strings.TrimSpace(actor) == "" || strings.TrimSpace(provider) == "" {
		return Step{}, errors.New("actor and provider required")
	}
	var result Step
	err := s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if err := checkIdentity(st, actor, provider, model); err != nil {
			return err
		}
		if st.Kind != "code" {
			return errors.New("manual steps cannot be claimed")
		}
		if st.State != "queued" {
			if st.State != "done" && equalValue(st.Coder, &actor) && equalValue(st.Provider, &provider) {
				result = st
				return nil
			}
			return errors.New("step is not available")
		}
		if st.Assignment == nil {
			var required bool
			if err := tx.QueryRowContext(ctx, `SELECT required FROM assignment_policy WHERE id=1`).Scan(&required); err != nil {
				return err
			}
			if required {
				return errors.New("step requires an orchestrator assignment")
			}
		}
		if err := eligibleCoder(ctx, tx, st, actor); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE steps SET state='coding',coder=?,provider=? WHERE plan=? AND key=?`, actor, provider, p, k); err != nil {
			return err
		}
		st.State = "coding"
		st.Coder = &actor
		st.Provider = &provider
		result = st
		return audit(ctx, tx, p, &k, "claimed", actor, provider)
	})
	if err != nil {
		return Step{}, err
	}
	return result, nil
}
func (s *Store) Submit(ctx context.Context, p int64, k, actor, sha string) error {
	return s.submit(ctx, p, k, actor, "", "", sha)
}
func (s *Store) SubmitWithIdentity(ctx context.Context, p int64, k, actor, provider, model, sha string) error {
	if strings.TrimSpace(provider) == "" {
		return errors.New("provider required")
	}
	return s.submit(ctx, p, k, actor, provider, model, sha)
}
func (s *Store) submit(ctx context.Context, p int64, k, actor, provider, model, sha string) error {
	if !submittedHead.MatchString(sha) {
		return errors.New("invalid patch SHA")
	}
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if err := checkIdentity(st, actor, provider, model); err != nil {
			return err
		}
		if st.Kind != "code" || st.State == "done" || !equalValue(st.Coder, &actor) || (provider != "" && !equalValue(st.Provider, &provider)) {
			return errors.New("only the assigned coder may submit unfinished work")
		}
		if equalValue(st.SHA, &sha) {
			if st.State == "coding" || st.State == "ci-rework" {
				return errors.New("rejected patch must be changed")
			}
			return nil
		}
		if st.State == "ci-rework" {
			if _, err := tx.ExecContext(ctx, `DELETE FROM queue_waits WHERE plan=? AND key=? AND phase='ci-rework'`, p, k); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE steps SET state='review',sha=? WHERE plan=? AND key=?`, sha, p, k); err != nil {
			return err
		}
		return audit(ctx, tx, p, &k, "submitted", actor, sha)
	})
}
func stringList(items ...string) string { b, _ := json.Marshal(items); return string(b) }
func (s *Store) Review(ctx context.Context, p int64, k, actor, provider, sha string, passed bool, notes string) error {
	if strings.TrimSpace(actor) == "" || strings.TrimSpace(provider) == "" || strings.TrimSpace(notes) == "" {
		return errors.New("reviewer, provider and notes required")
	}
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if st.State != "review" || !equalValue(st.SHA, &sha) {
			return errors.New("step is not awaiting review of that head")
		}
		if st.Coder == nil || st.Provider == nil || strings.EqualFold(*st.Coder, actor) || strings.EqualFold(*st.Provider, provider) {
			return errors.New("review must use an independent actor and provider")
		}
		state := "coding"
		if passed {
			state = "reviewed"
		}
		if _, err := tx.ExecContext(ctx, `UPDATE steps SET state=? WHERE plan=? AND key=?`, state, p, k); err != nil {
			return err
		}
		return audit(ctx, tx, p, &k, state, actor, stringList(provider, sha, notes))
	})
}
func completeIfLast(ctx context.Context, tx *sql.Tx, p int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE plans SET state='completed' WHERE id=? AND state='approved' AND NOT EXISTS(SELECT 1 FROM steps WHERE plan=? AND state!='done')`, p, p)
	return err
}
func (s *Store) VerifyManual(ctx context.Context, p int64, k, evidence string) error {
	if strings.TrimSpace(evidence) == "" {
		return errors.New("verification evidence required")
	}
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if st.Kind != "manual" || st.State != "queued" {
			return errors.New("expected queued manual step")
		}
		g, err := readGates(ctx, tx)
		if err != nil {
			return err
		}
		if reasons := g.blockers(st); len(reasons) > 0 {
			return errors.New(strings.Join(reasons, "; "))
		}
		if _, err = tx.ExecContext(ctx, `UPDATE steps SET state='done' WHERE plan=? AND key=?`, p, k); err != nil {
			return err
		}
		if err = completeIfLast(ctx, tx, p); err != nil {
			return err
		}
		return audit(ctx, tx, p, &k, "verified", "operator", evidence)
	})
}
func (s *Store) Observe(ctx context.Context, p int64, k, action, sha, evidence, actor string, expected *Step) error {
	if strings.TrimSpace(evidence) == "" || strings.TrimSpace(actor) == "" {
		return errors.New("observation actor and evidence required")
	}
	var from, to string
	switch action {
	case "pr":
		from, to = "reviewed", "ci"
	case "green":
		from, to = "ci", "ready-for-human"
	case "merged":
		from, to = "ready-for-human", "done"
	default:
		return errors.New("unknown observation")
	}
	return s.stepTx(ctx, p, k, func(tx *sql.Tx, st Step) error {
		if expected == nil {
			if st.Integration != nil || actor != "operator" {
				return errors.New("operator attestation requires a non-integrated step")
			}
		} else {
			if st.Integration == nil || expected.Integration == nil || *expected.Integration != *st.Integration {
				return errors.New("integration mismatch")
			}
			if expected.Plan != p || expected.Key != k || expected.State != st.State || !equalValue(expected.SHA, st.SHA) || !equalValue(expected.PR, st.PR) {
				return errors.New("step changed during reconciliation")
			}
		}
		if st.State != from || !equalValue(st.SHA, &sha) {
			return fmt.Errorf("%s requires %s state and exact submitted head", action, from)
		}
		pr := st.PR
		if action == "pr" {
			if !eligiblePR(st.Repo, evidence) {
				return errors.New("invalid PR URL for assigned repository")
			}
			if pr != nil && *pr != evidence {
				return errors.New("step already bound to a different PR")
			}
			pr = &evidence
		} else if pr == nil {
			return errors.New("step has no bound PR")
		}
		if _, err := tx.ExecContext(ctx, `UPDATE steps SET state=?,pr=? WHERE plan=? AND key=?`, to, pr, p, k); err != nil {
			return err
		}
		if to == "done" {
			if err := completeIfLast(ctx, tx, p); err != nil {
				return err
			}
		}
		return audit(ctx, tx, p, &k, action, actor, stringList(sha, evidence))
	})
}
