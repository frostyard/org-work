package acceptance_test

import (
	"fmt"
	"strings"
	"testing"
)

func TestOperatorQueueHolds(t *testing.T) {
	w := fresh(t)
	w.ok("require-assignments")
	w.ok("limits", "1", "1", "1")
	const key = "build"
	p := w.plan(step(key, "acme/lib"), step("other", "acme/lib"), manual("ship", key), manual("note"))
	fix := w.plan(step("fix", "acme/lib"))
	orch := orchestrator(w)
	cd := modelPeer(w, "coder", codexActor, "openai-codex", codexModel)
	rv := modelPeer(w, "reviewer", "reviewer-claude", "anthropic", claudeModel)
	peers := []*peer{orch, cd, rv, w.agent("owner", "planner", ""), w.agent("coordinator", "sync", ""), w.agent("observer", "observer", "")}
	// Exercise both CLI spellings and MCP-style names against every role while
	// the equivalent operator request is valid. A stale replay must also fail.
	operator := func(action, reason string) {
		t.Helper()
		last := w.lastStepEvent(p, key)
		args := []string{action, id(p), key, fmt.Sprint(last["id"])}
		input := obj{"plan": p, "key": key, "expected_event": last["id"], "reason": reason}
		if action == "hold-ci" {
			args = append(args, a, pr, reason, id(fix), "fix")
			input["sha"], input["pr"] = a, pr
			input["fix_plan"], input["fix_key"] = fix, "fix"
		} else {
			args = append(args, reason)
		}
		before := w.log(p)
		for _, peer := range peers {
			peer.denied(action, input)
			peer.denied(strings.ReplaceAll(action, "-", "_"), input)
		}
		equal(t, w.log(p), before)
		w.ok(args...)
		w.bad(args...)
		log := w.log(p)
		equal(t, log[:len(log)-1], before)
		event := log[len(log)-1]
		equal(t, event["step"], key)
		equal(t, event["actor"], "operator")
		equal(t, event["action"], action)
		if !strings.Contains(event["evidence"].(string), reason) {
			t.Fatal("missing operator reason in history")
		}
	}
	orch.call("assign_implementer", selection(p, key, codexActor, "original selection"))
	selected := w.row(p, key)
	w.ok("verify-manual", id(p), "note", "unrelated step changed")
	operator("hold-assignment", "cancelled before claim")
	held := w.row(p, key)
	equal(t, held["state"], "assignment-held")
	equal(t, held["assignment"], selected["assignment"])
	equal(t, held["hold"], obj{"reason": "cancelled before claim"})
	if len(held["blockers"].([]any)) == 0 {
		t.Fatal("suspended assignment lacks blocker")
	}
	cd.denied("claim", target(p, key))
	replace := selection(p, key, claudeActor, "cannot replace suspended selection")
	replace["replace"] = true
	orch.denied("assign_implementer", replace)
	equal(t, w.row(p, "other")["blockers"], []any{})
	orch.call("assign_implementer", selection(fix, "fix", codexActor, "worker available"))
	operator("resume-held", "old launch reconciled")
	equal(t, w.row(p, key), selected)

	cd.call("claim", target(p, key))
	cd.submit(p, key, a)
	rv.review(p, key, a, true)
	w.observe(p, key, "pr", a, pr)
	wake(w, a)
	ci := w.row(p, key)
	version := fmt.Sprint(w.lastStepEvent(p, key)["id"])
	w.bad("hold-ci", id(p), key, version, b, pr, "wrong head")
	w.bad("hold-ci", id(p), key, version, a, pr+"3", "wrong PR")
	equal(t, w.row(p, key), ci)
	operator("hold-ci", "base check failing")
	held = w.row(p, key)
	equal(t, held["state"], "ci-held")
	equal(t, held["hold"], obj{"reason": "base check failing", "fix_plan": float64(fix), "fix_key": "fix"})
	for _, field := range []string{"assignment", "coder", "provider", "sha", "pr"} {
		equal(t, held[field], ci[field])
	}
	if len(held["blockers"].([]any)) == 0 {
		t.Fatal("CI hold lacks blocker")
	}
	equal(t, w.row(p, "other")["blockers"], []any{"Repository branch limit"})
	equal(t, w.row(p, "ship")["blockers"], []any{"Waiting for build"})
	wake(w)
	w.bad("observe", id(p), key, "green", a, "stale green")
	cd.denied("submit_patch", patch(p, key, b))

	// The same worker can finish the upstream fix, but landing it cannot
	// resume the held PR or make its old checks valid.
	w.bad("resume-held", id(p), key, fmt.Sprint(w.lastStepEvent(p, key)["id"]), "fix not merged")
	w.ok("limits", "1", "2", "1")
	cd.call("claim", target(fix, "fix"))
	cd.submit(fix, "fix", c)
	rv.review(fix, "fix", c, true)
	w.observe(fix, "fix", "pr", c, "https://github.com/acme/lib/pull/7")
	w.observe(fix, "fix", "green", c, "passed")
	w.observe(fix, "fix", "merged", c, "human merged")
	equal(t, w.row(p, key), held)
	w.ok("limits", "1", "1", "1")
	operator("resume-held", "refresh against fixed base")
	rework := w.row(p, key)
	equal(t, rework["state"], "ci-rework")
	equal(t, rework["hold"], held["hold"])
	equal(t, w.row(p, "other")["blockers"], []any{"Active work limit", "Repository branch limit"})
	wake(w)
	w.bad("observe", id(p), key, "green", a, "old checks")
	cd.denied("submit_patch", patch(p, key, a))
	cd.submit(p, key, b)
	freshHead := w.row(p, key)
	equal(t, freshHead["state"], "review")
	equal(t, freshHead["pr"], pr)
	if _, present := freshHead["hold"]; present {
		t.Fatal("fresh submission retained the hold")
	}
	w.bad("observe", id(p), key, "green", b, "unreviewed")
	rv.review(p, key, b, true)
	w.observe(p, key, "pr", b, pr)
	wake(w, b)
	// A new failure can be held without a known upstream target.
	w.ok("hold-ci", id(p), key, fmt.Sprint(w.lastStepEvent(p, key)["id"]), b, pr, "new failure")
	equal(t, w.row(p, key)["hold"], obj{"reason": "new failure"})
}
