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

func TestManagedLaunchRejectsBadBinding(t *testing.T) {
	for _, model := range []string{"model", "A/", "/model", "B/model"} {
		if _, err := newServer(nil, "coder", "alice", "A", model, nil); err == nil {
			t.Errorf("accepted coder provider A with model %q", model)
		}
	}
	if _, err := newServer(nil, "orchestrator", "router", "", "", map[string]string{"alice": "no-provider"}); err == nil {
		t.Error("accepted malformed roster")
	}
}

func TestManagedAssignmentStdio(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	db := filepath.Join(t.TempDir(), "pilot.sqlite3")
	s, err := ledger.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	id, err := s.Propose(ctx, "proposer", "Managed coding", "requested")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.AcceptBatch(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	sha := strings.Repeat("a", 40)
	manifest := json.RawMessage(`[{"key":"work","repo":"org/repo","brief":"Change it","done":"It works","deps":[]}]`)
	if err := s.ApproveBatch(ctx, []ledger.Approval{{Plan: id, Revision: "https://github.com/org/plans/blob/" + sha + "/plan.md", Manifest: manifest}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RequireAssignments(ctx); err != nil {
		t.Fatal(err)
	}
	const model = "A/family/model"
	openCoder := func(actor, provider, model string) *sdk.ClientSession {
		return connectConfigured(t, ctx, db, "coder", actor, provider, &launchConfig{Model: model}, "board", "claim", "step_context", "submit_patch")
	}
	item := target{id, "work"}
	coder := openCoder("alice", "A", model)
	rejected(t, ctx, coder, "claim", item) // no selection yet
	roster := map[string]string{"alice": model, "bob": "B/model"}
	router := connectConfigured(t, ctx, db, "orchestrator", "router", "", &launchConfig{Roster: roster}, "assign_implementer", "board", "step_context")
	args := map[string]any{"plan": id, "key": "work", "implementer": "alice", "reason": "selected for this step"}
	for _, tool := range []string{"propose", "accept", "approve", "claim", "submit_patch", "review"} {
		rejected(t, ctx, router, tool, item)
	}
	for field, value := range map[string]any{"provider": "B", "model": "B/model", "actor": "bob", "implementer": "inactive", "reason": " ", "replace": "true"} {
		bad := maps.Clone(args)
		bad[field] = value
		rejected(t, ctx, router, "assign_implementer", bad)
	}
	initial := maps.Clone(args)
	initial["implementer"] = "bob"
	call(t, ctx, router, "assign_implementer", initial)
	rejected(t, ctx, router, "assign_implementer", args) // replacement is opt-in
	args["replace"] = true
	call(t, ctx, router, "assign_implementer", args)

	var board ledger.Board
	if err := json.Unmarshal([]byte(call(t, ctx, router, "board", nil)), &board); err != nil || len(board.Steps) != 1 || board.Steps[0].Assignment == nil {
		t.Fatalf("missing assignment: %+v, err=%v", board, err)
	}
	if a := board.Steps[0].Assignment; a.Actor != "alice" || a.Provider != "A" || a.Model != model || a.AssignedBy != "router" || a.Reason != args["reason"] {
		t.Fatalf("unexpected assignment: %+v", a)
	}
	bob := openCoder("bob", "B", "B/model")
	wrongModel := openCoder("alice", "A", "A/different")
	legacy := connect(t, ctx, db, "coder", "alice", "A", "board", "claim", "step_context", "submit_patch")
	wrong := []*sdk.ClientSession{bob, wrongModel, legacy}
	for _, session := range wrong {
		rejected(t, ctx, session, "claim", item)
	}
	rejected(t, ctx, coder, "claim", map[string]any{"plan": id, "key": "work", "model": model})
	rejected(t, ctx, coder, "assign_implementer", args)
	claim := call(t, ctx, coder, "claim", item)
	var row claimRow
	if err := json.Unmarshal([]byte(claim), &row); err != nil || row.State != "coding" || row.Provider == nil || *row.Provider != "A" || row.Coder == nil || *row.Coder != "alice" {
		t.Fatalf("managed claim = %s, err=%v", claim, err)
	}
	p := patch{item, sha}
	for _, session := range wrong {
		rejected(t, ctx, session, "claim", item) // recovery also checks identity
		rejected(t, ctx, session, "submit_patch", p)
	}
	rejected(t, ctx, coder, "submit_patch", map[string]any{"plan": id, "key": "work", "sha": sha, "model": model})
	call(t, ctx, coder, "submit_patch", p)

	rev := review{patch: p, Passed: true, Notes: "reviewed"}
	sameProvider := connect(t, ctx, db, "reviewer", "independent", "A", "board", "review", "review_blocked", "step_context")
	rejected(t, ctx, sameProvider, "review", rev)
	sameActor := connect(t, ctx, db, "reviewer", "alice", "B", "board", "review", "review_blocked", "step_context")
	rejected(t, ctx, sameActor, "review", rev)
	independent := connect(t, ctx, db, "reviewer", "independent", "B", "board", "review", "review_blocked", "step_context")
	call(t, ctx, independent, "review", rev)
}
