package acceptance_test

import (
	"context"
	"database/sql"
	_ "embed"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"
)

const (
	codexActor  = "implementer-codex"
	codexModel  = "openai-codex/test"
	claudeActor = "implementer-claude"
	claudeModel = "anthropic/test"
)

// The roster and worker identity are trusted process arguments, not tool inputs.
func managedPeer(w *world, flags ...string) *peer {
	w.t.Helper()
	cmd := w.command(w.t.Context(), append([]string{"mcp"}, flags...)...)
	cmd.Stderr = os.Stderr
	ctx, cancel := context.WithTimeout(w.t.Context(), 20*time.Second)
	defer cancel()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "assignment-acceptance", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		w.t.Fatalf("connect %v: %v", flags, err)
	}
	s := &peer{t: w.t, session: session}
	w.t.Cleanup(s.close)
	return s
}

func orchestrator(w *world) *peer {
	w.t.Helper()
	roster := w.file(map[string]string{codexActor: codexModel, claudeActor: claudeModel})
	return managedPeer(w, "--role", "orchestrator", "--actor", "main", "--roster", roster)
}

func modelPeer(w *world, role, actor, provider, model string) *peer {
	w.t.Helper()
	return managedPeer(w, "--role", role, "--actor", actor, "--provider", provider, "--model", model)
}

func selection(p int, key, actor, reason string) obj {
	r := target(p, key)
	r["implementer"], r["reason"] = actor, reason
	return r
}

func checkSelection(w *world, p int, key, actor, provider, model, reason string) {
	w.t.Helper()
	assignment, ok := w.row(p, key)["assignment"].(obj)
	if !ok {
		w.t.Fatalf("missing assignment for %d/%s", p, key)
	}
	for k, v := range (obj{"actor": actor, "provider": provider, "model": model, "reason": reason, "assigned_by": "main"}) {
		if got := assignment[k]; got != v {
			w.t.Errorf("assignment.%s = %#v; want %#v", k, got, v)
		}
	}
}

func TestManagedAssignmentAuthorityAndApproval(t *testing.T) {
	w := fresh(t)
	w.cli(true, "require-assignments")
	p := w.propose()
	orch := orchestrator(w)
	cd := modelPeer(w, "coder", codexActor, "openai-codex", codexModel)
	const key, reason = "build", "familiar with lib"
	args := selection(p, key, codexActor, reason)
	manifest := []obj{step(key, "acme/lib"), manual("signoff")}
	orch.denied("accept", obj{"plan": p})
	orch.denied("assign_implementer", args)
	equal(t, w.state(p), "proposed")
	w.ok("accept", id(p))
	orch.denied("approve", obj{"plan": p, "revision": revision, "manifest": manifest})
	orch.denied("assign_implementer", args)
	equal(t, w.state(p), "accepted")
	equal(t, len(w.board().Steps), 0)
	w.ok("approve", id(p), revision, w.file(manifest))

	before, history := w.board(), w.log(p)
	cd.denied("claim", target(p, key))
	cd.denied("assign_implementer", args)
	// Even an owner process named main does not get the orchestrator capability.
	w.agent("owner", "main", "").denied("assign_implementer", args)
	orch.denied("assign_implementer", selection(p, key, "not-in-roster", reason))
	for _, field := range []string{"actor", "assigned_by", "role", "provider", "model"} {
		forged := selection(p, key, codexActor, reason)
		forged[field] = "forged"
		orch.denied("assign_implementer", forged)
	}
	orch.denied("assign_implementer", selection(p, "signoff", codexActor, reason))
	orch.denied("verify_manual", obj{"plan": p, "key": "signoff", "evidence": "not an operator"})
	equal(t, w.board(), before)
	equal(t, w.log(p), history)

	equal(t, orch.call("assign_implementer", args), "Recorded")
	checkSelection(w, p, key, codexActor, "openai-codex", codexModel, reason)
	equal(t, w.row(p, key)["state"], "queued")
	w.ok("verify-manual", id(p), "signoff", "operator verified")
	equal(t, w.row(p, "signoff")["state"], "done")
}

func TestManagedClaimIdentityRestartAndIndependentReview(t *testing.T) {
	w := fresh(t)
	p := w.plan(step("build", "acme/lib"))
	const key, reason = "build", "implement library changes"
	tgt := target(p, key)
	// A client already connected before opt-in must not retain legacy claim rights.
	legacy := w.agent("coder", codexActor, "openai-codex")
	w.cli(true, "require-assignments")
	legacy.denied("claim", tgt)
	orch := orchestrator(w)
	equal(t, orch.call("assign_implementer", selection(p, key, codexActor, reason)), "Recorded")
	orch.close()
	checkSelection(w, p, key, codexActor, "openai-codex", codexModel, reason)
	wrong := []*peer{
		legacy,
		modelPeer(w, "coder", "other", "openai-codex", codexModel),
		modelPeer(w, "coder", codexActor, "anthropic", claudeModel),
		modelPeer(w, "coder", codexActor, "openai-codex", "openai-codex/other"),
	}
	denyClaims := func() {
		t.Helper()
		row, log := w.row(p, key), w.log(p)
		for _, s := range wrong {
			s.denied("claim", tgt)
		}
		equal(t, w.row(p, key), row)
		equal(t, w.log(p), log)
	}
	denyClaims()
	spoof := target(p, key)
	spoof["model"] = codexModel
	legacy.denied("claim", spoof)
	cd := modelPeer(w, "coder", codexActor, "openai-codex", codexModel)
	claimed := cd.call("claim", tgt).(obj)
	equal(t, claimed["state"], "coding")
	equal(t, claimed["coder"], codexActor)
	equal(t, claimed["provider"], "openai-codex")
	cd.close()
	// Recovery must recheck all bindings, not just the original claim.
	denyClaims()
	log := w.log(p)
	for _, s := range wrong {
		s.denied("submit_patch", patch(p, key, a))
	}
	equal(t, w.log(p), log)
	cd = modelPeer(w, "coder", codexActor, "openai-codex", codexModel)
	equal(t, cd.call("claim", tgt), claimed)
	equal(t, w.log(p), log)
	checkSelection(w, p, key, codexActor, "openai-codex", codexModel, reason)
	cd.submit(p, key, a)
	modelPeer(w, "reviewer", codexActor, "anthropic", claudeModel).denied("review", review(p, key, a, true))
	modelPeer(w, "reviewer", "reviewer", "openai-codex", "openai-codex/different").denied("review", review(p, key, a, true))
	equal(t, w.row(p, key)["state"], "review")
	modelPeer(w, "reviewer", "reviewer", "anthropic", claudeModel).review(p, key, a, true)
	equal(t, w.row(p, key)["state"], "reviewed")
}

func TestManagedReassignmentRequiresExplicitReplaceBeforeClaim(t *testing.T) {
	w := fresh(t)
	w.cli(true, "require-assignments")
	p := w.plan(step("build", "acme/lib"))
	orch := orchestrator(w)
	first := selection(p, "build", codexActor, "initial selection")
	second := selection(p, "build", claudeActor, "capacity changed")
	equal(t, orch.call("assign_implementer", first), "Recorded")
	log := w.log(p)
	orch.denied("assign_implementer", second)
	second["replace"] = false
	orch.denied("assign_implementer", second)
	equal(t, w.log(p), log)
	checkSelection(w, p, "build", codexActor, "openai-codex", codexModel, "initial selection")
	second["replace"] = true
	equal(t, orch.call("assign_implementer", second), "Recorded")
	checkSelection(w, p, "build", claudeActor, "anthropic", claudeModel, "capacity changed")
	tgt := target(p, "build")
	modelPeer(w, "coder", codexActor, "openai-codex", codexModel).denied("claim", tgt)
	cd := modelPeer(w, "coder", claudeActor, "anthropic", claudeModel)
	equal(t, cd.call("claim", tgt).(obj)["coder"], claudeActor)
	first["replace"] = true
	log = w.log(p)
	orch.denied("assign_implementer", first)
	equal(t, w.log(p), log)
	checkSelection(w, p, "build", claudeActor, "anthropic", claudeModel, "capacity changed")
}

//go:embed testdata/pre-assignment.sql
var legacyAssignmentFixture string

// The first current binary to open this historical ledger is a provider-only
// coder. It must be able to claim existing work without an operator migration.
func TestUnmanagedLegacyClaim(t *testing.T) {
	w := fresh(t)
	w.db = filepath.Join(w.dir, "legacy.sqlite3")
	db, err := sql.Open("sqlite", w.db)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.ExecContext(t.Context(), legacyAssignmentFixture)
	closeErr := db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	const p = 1
	cd := w.agent("coder", "legacy", "original-provider")
	claimed := cd.call("claim", target(p, "build")).(obj)
	equal(t, claimed["coder"], "legacy")
	equal(t, claimed["state"], "coding")
	cd.close()
	equal(t, w.agent("coder", "legacy", "original-provider").call("claim", target(p, "build")), claimed)
	equal(t, actions(w.log(p)), []string{"proposed", "accepted", "approved", "claimed"})
}
