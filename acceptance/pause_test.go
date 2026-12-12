package acceptance_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestOperatorPauseRoundTrip(t *testing.T) {
	w := fresh(t)
	w.ok("require-assignments")
	w.ok("limits", "1", "1", "1")
	const key, actor = "build", "implementer-river"
	p := w.plan(step(key, "acme/lib"), step("other", "acme/lib"), manual("ship", key), manual("note"))
	roster := w.file(map[string]string{actor: "demo/model", "implementer-lake": "demo/model"})
	orch := managedPeer(w, "--role", "orchestrator", "--actor", "dispatch", "--roster", roster)
	cd := modelPeer(w, "coder", actor, "demo", "demo/model")
	rv := modelPeer(w, "reviewer", "reviewer-birch", "studio", "studio/model")
	peers := []*peer{orch, cd, rv, w.agent("owner", "planner", ""), w.agent("coordinator", "sync", ""), w.agent("observer", "reader", "")}
	orch.call("assign_implementer", selection(p, key, actor, "initial selection"))
	w.ok("verify-manual", id(p), "note", "unrelated step changed")

	// Each CLI call reopens the ledger. Keep the original workers connected
	// to check that stale launches cannot use their binding through a pause.
	cycle := func(phase, head string) {
		t.Helper()
		before, history := w.row(p, key), w.log(p)
		equal(t, before["state"], phase)
		prior := w.lastStepEvent(p, key)["id"]
		version := fmt.Sprint(prior)
		const reason = "check worker availability"
		args := []string{"pause", id(p), key, version, phase, head, reason}
		if phase == "queued" {
			for _, peer := range peers {
				peer.denied("pause", obj{"plan": p, "key": key, "event": prior, "phase": phase, "sha": "", "reason": reason})
			}
		}
		wrong := "-"
		if head == "-" {
			wrong = a
		}
		w.bad("pause", id(p), key, version, phase, wrong, reason)
		w.bad("pause", id(p), key, version, "ready-for-human", head, reason)
		equal(t, w.log(p), history)
		w.ok(args...)
		paused := w.lastStepEvent(p, key)
		equal(t, paused["action"], "paused")
		equal(t, paused["actor"], "operator")
		if !strings.Contains(paused["evidence"].(string), reason) {
			t.Fatal("missing pause reason in history")
		}
		row := w.row(p, key)
		equal(t, row["state"], "paused")
		equal(t, row["pause"], obj{"phase": phase, "reason": reason, "event": prior})
		if len(row["blockers"].([]any)) == 0 {
			t.Fatal("paused step lacks blocker")
		}
		for _, field := range []string{"assignment", "coder", "provider", "sha", "pr", "hold"} {
			equal(t, row[field], before[field])
		}
		other := []any{}
		if head != "-" {
			other = append(other, "Repository branch limit")
		}
		equal(t, w.row(p, "other")["blockers"], other)
		equal(t, w.row(p, "ship")["blockers"], []any{"Waiting for build"})
		wake(w)
		cd.denied("claim", target(p, key))
		cd.denied("submit_patch", patch(p, key, c))
		switch phase {
		case "queued":
			orch.denied("assign_implementer", selection(p, key, actor, "initial selection"))
			for _, peer := range peers {
				peer.denied("unpause", obj{"plan": p, "key": key, "event": paused["id"], "reason": "resume"})
			}
		case "coding":
			if head == "-" {
				orch.call("assign_implementer", selection(p, "other", actor, "worker free"))
				w.bad("unpause", id(p), key, fmt.Sprint(paused["id"]), "worker now assigned elsewhere")
				next := selection(p, "other", "implementer-lake", "free original worker")
				next["replace"] = true
				orch.call("assign_implementer", next)
			}
		case "review":
			rv.denied("review", review(p, key, head, true))
		case "reviewed":
			w.bad("observe", id(p), key, "pr", head, pr)
		case "ci":
			w.bad("observe", id(p), key, "green", head, "checks passed")
		}
		w.bad("unpause", id(p), key, version, "stale event")
		equal(t, w.row(p, key), row)
		equal(t, w.lastStepEvent(p, key), paused)
		w.ok("unpause", id(p), key, fmt.Sprint(paused["id"]), "resume work")
		w.bad(args...) // Same phase and head, but the original event is stale.
		equal(t, w.row(p, key), before)
		resumed := w.lastStepEvent(p, key)
		equal(t, resumed["action"], "unpaused")
		equal(t, resumed["actor"], "operator")
		if !strings.Contains(resumed["evidence"].(string), "resume work") {
			t.Fatal("missing unpause reason in history")
		}
	}

	cycle("queued", "-")
	cd.call("claim", target(p, key))
	cycle("coding", "-")
	cd.submit(p, key, a)
	cycle("review", a)
	rv.review(p, key, a, false)
	cycle("coding", a) // A rejected patch is still a submitted head.
	cd.denied("submit_patch", patch(p, key, a))
	cd.submit(p, key, b)
	rv.review(p, key, b, true)
	cycle("reviewed", b)
	w.observe(p, key, "pr", b, pr)
	cycle("ci", b)
	wake(w, b)
	w.ok("hold-ci", id(p), key, fmt.Sprint(w.lastStepEvent(p, key)["id"]), b, pr, "refresh needed")
	held := fmt.Sprint(w.lastStepEvent(p, key)["id"])
	w.bad("pause", id(p), key, held, "ci-held", b, "already held")
	w.bad("unpause", id(p), key, held, "cannot lift a hold")
	w.ok("resume-held", id(p), key, held, "base fixed")
	cycle("ci-rework", b)
	cd.denied("submit_patch", patch(p, key, b))
	cd.submit(p, key, c)
	rv.review(p, key, c, true)
	w.observe(p, key, "pr", c, pr)
	w.observe(p, key, "green", c, "passed")
	w.bad("pause", id(p), key, fmt.Sprint(w.lastStepEvent(p, key)["id"]), "ready-for-human", c, "outside scope")
}
