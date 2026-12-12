package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/frostyard/org-work/internal/ledger"
)

type result struct {
	Status   string `json:"status"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	PR       string `json:"pr,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}
type pending string

func (p pending) Error() string { return string(p) }
func stopped(state string, err error) result {
	status := "blocked"
	var p pending
	if errors.As(err, &p) {
		status = "waiting"
	}
	return result{Status: status, State: state, Reason: err.Error()}
}

// Reconcile uses a read-only snapshot for remote requests. Observe compares
// the snapshot again inside the write transaction, including the bound PR.
func (c *Client) Reconcile(ctx context.Context, s *ledger.Store, actor string, p int64, k string) (any, error) {
	board, err := s.Board(ctx)
	if err != nil {
		return nil, err
	}
	for _, step := range board.Steps {
		if step.Plan == p && step.Key == k {
			return c.step(ctx, s, actor, step), nil
		}
	}
	return nil, fmt.Errorf("unknown step %d/%s", p, k)
}

func (c *Client) step(ctx context.Context, s *ledger.Store, actor string, step ledger.Step) result {
	stop := func(err error) result { return stopped(step.State, err) }
	if step.Integration == nil {
		return stop(errors.New("step has no integration"))
	}
	switch step.State {
	case "done":
		return result{Status: "done", State: "done"}
	case "reviewed", "ci", "ready-for-human":
	default:
		reason := strings.Join(step.Blockers, "; ")
		if reason == "" {
			reason = "awaiting independent review"
		}
		return stop(pending(reason))
	}
	if step.SHA == nil || !shaRE.MatchString(*step.SHA) {
		return stop(errors.New("invalid reviewed head"))
	}
	if step.State != "reviewed" && step.PR == nil {
		return stop(errors.New("missing bound PR"))
	}
	a, err := c.session(ctx, step.Repo)
	if err != nil {
		return stop(err)
	}
	pr, err := a.resolve(step)
	if err != nil {
		return stop(err)
	}
	var action, next, proof string
	switch step.State {
	case "reviewed":
		action, next, proof = "pr", "ci", pr.URL
	case "ci":
		action, next = "green", "ready-for-human"
		proof, err = a.green(step, pr)
	case "ready-for-human":
		action, next = "merged", "done"
		proof, err = a.completion(step, pr)
	}
	if err != nil {
		return stop(err)
	}
	if err = s.Observe(ctx, step.Plan, step.Key, action, *step.SHA, proof, actor, &step); err != nil {
		// A concurrent submission or reconciliation can invalidate the
		// snapshot. Do not report the rejected observation as progress.
		if board, readErr := s.Board(ctx); readErr == nil {
			for _, current := range board.Steps {
				if current.Plan == step.Plan && current.Key == step.Key {
					return stopped(current.State, err)
				}
			}
		}
		return stop(err)
	}
	return result{Status: "advanced", State: next, PR: pr.URL, Evidence: proof}
}

var shaRE = regexp.MustCompile(`^[a-f0-9]{40}$`)
var prRE = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([1-9][0-9]*)$`)

func prNumber(raw, repo string) (int64, error) {
	m := prRE.FindStringSubmatch(raw)
	if m == nil || !strings.EqualFold(m[1], repo) {
		return 0, errors.New("invalid canonical PR URL")
	}
	return strconv.ParseInt(m[2], 10, 64)
}

type repository struct {
	Name string `json:"full_name"`
}
type ref struct {
	Ref, SHA string
	Repo     repository
}
type pull struct {
	Number     int64
	URL        string `json:"html_url"`
	State      string
	Merged     *bool
	Head, Base ref
	Labels     []struct{ Name string }
	MergeSHA   string                       `json:"merge_commit_sha"`
	By         struct{ Type, Login string } `json:"merged_by"`
}

func (p pull) has(label string) bool {
	for _, l := range p.Labels {
		if l.Name == label {
			return true
		}
	}
	return false
}
func (a *api) fetchPR(step ledger.Step, n int64) (p pull, err error) {
	if n <= 0 {
		return p, errors.New("invalid PR number")
	}
	if err = a.json("GET", fmt.Sprintf("/pulls/%d", n), nil, &p); err != nil {
		return
	}
	i := step.Integration
	num, e := prNumber(p.URL, step.Repo)
	if e != nil || num != n || p.Number != n || (step.PR != nil && *step.PR != p.URL) {
		return p, errors.New("PR number or URL mismatch")
	}
	if !strings.EqualFold(p.Head.Repo.Name, step.Repo) || !strings.EqualFold(p.Base.Repo.Name, step.Repo) || p.Head.Ref != i.Head || p.Base.Ref != i.Base || p.Head.SHA != *step.SHA {
		return p, errors.New("PR branch, repository or reviewed head mismatch")
	}
	if p.Merged == nil || !(p.State == "open" && !*p.Merged || p.State == "closed" && *p.Merged) {
		return p, errors.New("PR is not open or merged")
	}
	return
}
func (a *api) tip(branch string) (string, error) {
	var b struct{ Commit struct{ SHA string } }
	if err := a.json("GET", "/branches/"+url.PathEscape(branch), nil, &b); err != nil {
		return "", err
	}
	if !shaRE.MatchString(b.Commit.SHA) {
		return "", errors.New("invalid branch tip SHA")
	}
	return b.Commit.SHA, nil
}
func (a *api) resolve(step ledger.Step) (pull, error) {
	if step.PR != nil {
		n, err := prNumber(*step.PR, step.Repo)
		if err != nil {
			return pull{}, err
		}
		return a.fetchPR(step, n)
	}
	i := step.Integration
	owner, _, _ := strings.Cut(step.Repo, "/")
	type number struct{ Number int64 }
	prs, err := collection[number](a, "/pulls", "", url.Values{"head": {owner + ":" + i.Head}, "state": {"all"}})
	if err != nil {
		return pull{}, err
	}
	if len(prs) > 1 {
		return pull{}, errors.New("ambiguous PR for approved head")
	}
	if len(prs) == 1 {
		return a.fetchPR(step, prs[0].Number)
	}
	tip, err := a.tip(i.Head)
	if err != nil {
		return pull{}, err
	}
	if tip != *step.SHA {
		return pull{}, errors.New("head branch tip differs from reviewed SHA")
	}
	title := []rune(step.Brief)
	if len(title) > 240 {
		title = title[:240]
	}
	var created number
	if err = a.json("POST", "/pulls", map[string]string{"head": i.Head, "base": i.Base, "title": string(title), "body": step.Done}, &created); err != nil {
		return pull{}, err
	}
	return a.fetchPR(step, created.Number)
}
func evidence(v any) (string, error) { b, err := json.Marshal(v); return string(b), err }
