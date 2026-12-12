package mcp

import (
	"context"
	"encoding/json"
	"maps"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frostyard/org-work/internal/ledger"
)

func TestReviewAttemptsStdio(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	t.Cleanup(cancel)
	db := filepath.Join(t.TempDir(), "attempt.sqlite")
	s, err := ledger.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	id, err := s.Propose(ctx, "planner", "Review", "requested")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptBatch(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	manifest := json.RawMessage(`[{"key":"work","repo":"org/repo","brief":"Scoped","done":"Proof","deps":[]},{"key":"other","repo":"org/other","brief":"Unrelated","done":"Proof","deps":[]}]`)
	if err := s.ApproveBatch(ctx, []ledger.Approval{{Plan: id, Revision: "https://github.com/org/plans/blob/" + sha + "/plan.md", Manifest: manifest}}); err != nil {
		t.Fatal(err)
	}
	item := target{id, "work"}
	router := connectConfigured(t, ctx, db, "orchestrator", "router", "", &launchConfig{Roster: map[string]string{"maker": "A/m", "alternate": "B/m"}}, "assign_implementer", "board", "step_context")
	coder := connectConfigured(t, ctx, db, "coder", "maker", "A", &launchConfig{Model: "A/m"}, "board", "claim", "step_context", "submit_patch")
	openReviewer := func() *sdk.ClientSession {
		return connect(t, ctx, db, "reviewer", "critic", "B", "board", "review", "review_blocked", "step_context")
	}
	reviewer := openReviewer()
	snapshot := func(session *sdk.ClientSession) ledger.StepContext {
		t.Helper()
		var c ledger.StepContext
		text := call(t, ctx, session, "step_context", item)
		if err := json.Unmarshal([]byte(text), &c); err != nil || strings.Contains(text, "Unrelated") || !c.Approved || c.Step.Key != item.Key {
			t.Fatal(text, err)
		}
		return c
	}
	call(t, ctx, router, "assign_implementer", assignment{item, "maker", "chosen", false})
	call(t, ctx, router, "assign_implementer", assignment{target{id, "other"}, "alternate", "chosen", false})
	if len(snapshot(router).Reservations) != 2 || len(snapshot(coder).Reservations) != 1 || len(snapshot(reviewer).Reservations) != 0 {
		t.Fatal("incorrect role scope")
	}
	call(t, ctx, coder, "claim", item)
	call(t, ctx, coder, "submit_patch", patch{item, sha})
	c := snapshot(reviewer)
	if c.Attempt == nil || *c.Attempt != c.LatestEvent || c.LatestAction != "submitted" {
		t.Fatal(c)
	}
	args := map[string]any{"plan": id, "key": "work", "sha": sha, "attempt": *c.Attempt, "reason": "tool missing", "missing": "scan", "completed": "unit tests", "requires": "install tool"}
	for _, session := range []*sdk.ClientSession{router, coder} {
		rejected(t, ctx, session, "review_blocked", args)
	}
	for key, value := range map[string]any{"actor": "forged", "provider": "C", "model": "C/m", "passed": false, "attempt": 0, "missing": "", "reason": " ", "completed": "\n", "requires": "\t"} {
		bad := maps.Clone(args)
		bad[key] = value
		rejected(t, ctx, reviewer, "review_blocked", bad)
		delete(bad, key)
		if _, required := args[key]; required {
			rejected(t, ctx, reviewer, "review_blocked", bad)
		}
	}
	rejected(t, ctx, reviewer, "step_context", target{id, "not-found"})
	rejected(t, ctx, reviewer, "pause", args)
	verdict := map[string]any{"plan": id, "key": "work", "sha": sha, "attempt": 0, "passed": true, "notes": "verified"}
	rejected(t, ctx, reviewer, "review", verdict)
	verdict["attempt"] = nil
	rejected(t, ctx, reviewer, "review", verdict)
	verdict["attempt"] = *c.Attempt
	if call(t, ctx, reviewer, "review_blocked", args) != "Recorded" {
		t.Fatal("unexpected acknowledgement")
	}
	if err := reviewer.Close(); err != nil {
		t.Fatal(err)
	}
	reviewer = openReviewer()
	call(t, ctx, reviewer, "review_blocked", args)
	rejected(t, ctx, reviewer, "review", verdict)
	blocked := snapshot(router)
	if blocked.Attempt != nil || blocked.ReviewBlocked == nil || blocked.ReviewBlocked.Provider != "B" || blocked.LatestActor != "critic" || blocked.LatestAction != "review-blocked" || blocked.Step.State != "review" {
		t.Fatal(blocked)
	}
	if err := s.Pause(ctx, id, "work", blocked.LatestEvent, "review", sha, "wait"); err != nil {
		t.Fatal(err)
	}
	if err := s.Unpause(ctx, id, "work", snapshot(router).LatestEvent, "restored"); err != nil {
		t.Fatal(err)
	}
	rejected(t, ctx, reviewer, "review", verdict)
	rejected(t, ctx, reviewer, "review_blocked", args)
	resumed := snapshot(reviewer)
	if resumed.Attempt == nil || resumed.LatestAction != "unpaused" {
		t.Fatal(resumed)
	}
	verdict["attempt"] = *resumed.Attempt
	call(t, ctx, reviewer, "review", verdict)
	call(t, ctx, reviewer, "review", verdict)
	verdict["passed"] = false
	rejected(t, ctx, reviewer, "review", verdict)
	if got := snapshot(router); got.Step.State != "reviewed" || got.Attempt != nil {
		t.Fatal(got)
	}
}
