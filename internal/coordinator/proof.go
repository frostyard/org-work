package coordinator

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/frostyard/org-work/internal/ledger"
)

type check struct {
	ID                       int64
	Name, Status, Conclusion string
	Head                     string `json:"head_sha"`
	App                      struct{ Slug string }
	Suite                    struct{ ID int64 } `json:"check_suite"`
}
type workflow struct {
	ID            int64
	Suite         int64  `json:"check_suite_id"`
	SHA           string `json:"head_sha"`
	Event, Status string
	Branch        string                   `json:"head_branch"`
	Repo          repository               `json:"head_repository"`
	Pulls         []struct{ Number int64 } `json:"pull_requests"`
	Attempt       int64                    `json:"run_attempt"`
	Started       string                   `json:"run_started_at"`
}
type artifact struct {
	ID      int64
	Name    string
	Expired *bool
	Size    *int64 `json:"size_in_bytes"`
	Created string `json:"created_at"`
}

func completed(status, what string) error {
	switch status {
	case "completed":
		return nil
	case "queued", "in_progress", "requested", "waiting", "pending":
		return pending(what + " has not completed")
	default:
		return fmt.Errorf("invalid %s status", what)
	}
}

func (a *api) green(step ledger.Step, pr pull) (string, error) {
	i, sha := step.Integration, *step.SHA
	checks, err := collection[check](a, "/commits/"+sha+"/check-runs", "check_runs", url.Values{"filter": {"latest"}, "check_name": {i.Check}})
	if err != nil {
		return "", err
	}
	if len(checks) == 0 {
		return "", pending("awaiting named check")
	}
	if len(checks) != 1 {
		return "", errors.New("ambiguous named check")
	}
	c := checks[0]
	if c.ID <= 0 || c.Name != i.Check || c.Head != sha || c.App.Slug != "github-actions" || c.Suite.ID <= 0 {
		return "", errors.New("check provenance mismatch")
	}
	if err = completed(c.Status, "check"); err != nil {
		return "", err
	}
	if c.Conclusion != "success" {
		return "", errors.New("named check was not successful")
	}
	runs, err := collection[workflow](a, "/actions/runs", "workflow_runs", url.Values{"event": {"pull_request"}, "head_sha": {sha}, "check_suite_id": {strconv.FormatInt(c.Suite.ID, 10)}})
	if err != nil {
		return "", err
	}
	if len(runs) != 1 {
		return "", errors.New("expected exactly one workflow run")
	}
	r := runs[0]
	found := false
	for _, p := range r.Pulls {
		if p.Number == pr.Number {
			found = true
		}
	}
	if !found || r.ID <= 0 || r.Attempt <= 0 || r.Suite != c.Suite.ID || r.SHA != sha || r.Event != "pull_request" || r.Branch != i.Head || !strings.EqualFold(r.Repo.Name, step.Repo) {
		return "", errors.New("workflow run does not identify the reviewed patch and PR")
	}
	if err = completed(r.Status, "workflow run"); err != nil {
		return "", err
	}
	arts, err := collection[artifact](a, fmt.Sprintf("/actions/runs/%d/artifacts", r.ID), "artifacts", url.Values{"name": {i.Artifact}})
	if err != nil {
		return "", err
	}
	var named []artifact
	for _, art := range arts {
		if art.Name == i.Artifact {
			named = append(named, art)
		}
	}
	if len(named) != 1 {
		return "", errors.New("expected one artifact with approved name")
	}
	art := named[0]
	if art.ID <= 0 || art.Expired == nil || *art.Expired || art.Size == nil || *art.Size < 0 || *art.Size > maxArchive {
		return "", errors.New("invalid, expired or oversized artifact")
	}
	if r.Attempt > 1 {
		start, e1 := time.Parse(time.RFC3339Nano, r.Started)
		created, e2 := time.Parse(time.RFC3339Nano, art.Created)
		if e1 != nil || e2 != nil || created.Before(start) {
			return "", errors.New("artifact not proven to belong to current run attempt")
		}
	}
	archive, err := a.archive(art.ID)
	if err != nil {
		return "", err
	}
	if err = verifyZIP(archive, i); err != nil {
		return "", err
	}
	current, err := a.fetchPR(step, pr.Number)
	if err != nil {
		return "", err
	}
	if current.Labels == nil {
		return "", errors.New("GitHub did not return the PR labels")
	}
	if !current.has(i.Label) {
		if *current.Merged {
			return "", errors.New("merged PR lacks approved label")
		}
		if err = a.json("POST", fmt.Sprintf("/issues/%d/labels", pr.Number), map[string][]string{"labels": {i.Label}}, nil); err != nil {
			return "", err
		}
	}
	current, err = a.fetchPR(step, pr.Number)
	if err != nil {
		return "", err
	}
	if !current.has(i.Label) {
		return "", errors.New("approved label missing on readback")
	}
	return evidence(map[string]any{"run": r.ID, "attempt": r.Attempt, "artifact": art.ID, "check": c.ID, "label": i.Label})
}

func verifyZIP(b []byte, i *ledger.Integration) error {
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	var entry *zip.File
	for _, f := range z.File {
		if f.Name == i.Path {
			if entry != nil {
				return errors.New("duplicate approved path in ZIP")
			}
			entry = f
		}
	}
	if entry == nil || !entry.Mode().IsRegular() || entry.UncompressedSize64 != uint64(len(i.Content)) {
		return errors.New("missing or incorrect approved file in ZIP")
	}
	r, err := entry.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	data, err := bounded(r, int64(len(i.Content)))
	if err != nil {
		return err
	}
	if !bytes.Equal(data, []byte(i.Content)) {
		return errors.New("artifact content differs from approved bytes")
	}
	return nil
}

func (a *api) completion(step ledger.Step, pr pull) (string, error) {
	i := step.Integration
	if !pr.has(i.Label) {
		return "", errors.New("approved label is missing")
	}
	if !*pr.Merged {
		return "", pending("awaiting human merge")
	}
	if pr.By.Type != "User" || pr.By.Login == "" || !shaRE.MatchString(pr.MergeSHA) {
		return "", errors.New("missing human merger or valid merge SHA")
	}
	var repo struct {
		Default string `json:"default_branch"`
	}
	if err := a.json("GET", "", nil, &repo); err != nil {
		return "", err
	}
	if repo.Default != i.Base {
		return "", errors.New("default branch differs from approved base")
	}
	tip, err := a.tip(i.Base)
	if err != nil {
		return "", err
	}
	revs := []string{pr.MergeSHA}
	if tip != pr.MergeSHA {
		var comparison struct{ Status string }
		if err = a.json("GET", "/compare/"+pr.MergeSHA+"..."+tip, nil, &comparison); err != nil {
			return "", err
		}
		if comparison.Status != "ahead" {
			return "", errors.New("default branch no longer contains merge")
		}
		revs = append(revs, tip)
	}
	for _, rev := range revs {
		var file struct {
			Type, Encoding, Content string
			Target                  *string
			Submodule               *string `json:"submodule_git_url"`
		}
		if err = a.json("GET", "/contents/"+i.Path+"?ref="+rev, nil, &file); err != nil {
			return "", err
		}
		if file.Type != "file" || file.Encoding != "base64" || file.Target != nil || file.Submodule != nil {
			return "", errors.New("expected ordinary base64 file at approved path")
		}
		b, err := base64.StdEncoding.DecodeString(file.Content)
		if err != nil || !bytes.Equal(b, []byte(i.Content)) {
			return "", fmt.Errorf("approved content mismatch at %s", rev)
		}
	}
	return evidence(map[string]string{"merge": pr.MergeSHA, "default_head": tip, "merged_by": pr.By.Login})
}
