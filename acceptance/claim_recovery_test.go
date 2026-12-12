package acceptance_test

import (
	"fmt"
	"strings"
	"testing"
)

func (w *world) lastStepEvent(p int, key string) obj {
	w.t.Helper()
	log := w.log(p)
	for i := len(log) - 1; i >= 0; i-- {
		if log[i]["step"] == key {
			return log[i]
		}
	}
	w.t.Fatalf("no event for %d/%s", p, key)
	return nil
}

func TestOperatorClaimRecovery(t *testing.T) {
	for _, action := range []string{"park", "safety-hold", "reassign"} {
		t.Run(action, func(t *testing.T) {
			w := fresh(t)
			w.ok("require-assignments")
			w.ok("limits", "1", "1", "1")
			const key = "build"
			p := w.plan(step(key, "acme/lib"), step("other", "acme/lib"), manual("note"))
			roster := w.file(map[string]string{codexActor: codexModel, claudeActor: claudeModel, "implementer-third": "demo/test"})
			orch := managedPeer(w, "--role", "orchestrator", "--actor", "main", "--roster", roster)
			old := modelPeer(w, "coder", codexActor, "openai-codex", codexModel)
			first := selection(p, key, codexActor, "initial selection")
			orch.call("assign_implementer", first)
			selected := w.lastStepEvent(p, key)
			old.call("claim", target(p, key))
			claimed := w.lastStepEvent(p, key)
			// An unrelated step can change without invalidating this step's event ID.
			w.ok("verify-manual", id(p), "note", "done")
			before, history := w.board(), w.log(p)
			equal(t, w.row(p, "other")["blockers"], []any{"Active work limit", "Repository branch limit"})
			previous := w.row(p, key)["assignment"]
			w.bad("recover", id(p), key, fmt.Sprint(selected["id"]), "park", "stale snapshot")
			orch.denied("recover", obj{"plan": p, "key": key, "expected_event": claimed["id"], "action": "park", "reason": "not the operator"})
			equal(t, w.board(), before)
			equal(t, w.log(p), history)

			reason := "Operator requested " + action
			args := []string{"recover", id(p), key, fmt.Sprint(claimed["id"]), action, reason}
			if action == "reassign" {
				args = append(args, claudeActor)
			}
			w.ok(args...)
			w.bad(args...) // Replay of the stale operator request.
			row := w.row(p, key)
			for _, field := range []string{"assignment", "coder", "provider", "sha", "pr"} {
				equal(t, row[field], nil)
			}
			equal(t, w.board().Plans, before.Plans)
			equal(t, w.row(p, "other")["blockers"], []any{})
			r := row["recovery"].(obj)
			equal(t, r["action"], action)
			equal(t, r["previous"], previous)
			equal(t, r["retired"], []any{codexActor})
			equal(t, r["reason"], reason)
			event := w.lastStepEvent(p, key)
			equal(t, event["actor"], "operator")
			equal(t, event["action"], map[string]string{"park": "parked", "safety-hold": "safety-held", "reassign": "reassignment-requested"}[action])
			if !strings.Contains(event["evidence"].(string), reason) {
				t.Fatal("operator reason missing from audit")
			}
			old.denied("claim", target(p, key))
			old.denied("submit_patch", patch(p, key, a))
			next := selection(p, key, claudeActor, "new selection")
			if action == "reassign" {
				equal(t, r["preferred"], claudeActor)
				orch.denied("assign_implementer", selection(p, key, "implementer-third", "wrong target"))
			} else {
				equal(t, row["state"], "parked")
				if len(row["blockers"].([]any)) == 0 {
					t.Fatal("held step has no blocker")
				}
				orch.denied("assign_implementer", next)
				version := fmt.Sprint(event["id"])
				if action == "safety-hold" {
					w.bad("recover", id(p), key, version, "release", "cannot release")
					w.bad("recover", id(p), key, version, "reassign", "cannot reassign", claudeActor)
					equal(t, w.row(p, key), row)
					equal(t, w.lastStepEvent(p, key), event)
					return
				}
				w.ok("recover", id(p), key, version, "release", "resume")
				released := w.lastStepEvent(p, key)
				equal(t, released["action"], "released")
				equal(t, released["actor"], "operator")
			}

			queued := w.row(p, key)
			equal(t, queued["state"], "queued")
			equal(t, queued["assignment"], nil)
			orch.denied("assign_implementer", first)
			freshCoder := modelPeer(w, "coder", claudeActor, "anthropic", claudeModel)
			freshCoder.denied("claim", target(p, key))
			orch.call("assign_implementer", next)
			equal(t, freshCoder.call("claim", target(p, key)).(obj)["coder"], claudeActor)
			old.denied("submit_patch", patch(p, key, a))
			freshCoder.submit(p, key, b)
			w.bad("recover", id(p), key, fmt.Sprint(w.lastStepEvent(p, key)["id"]), "park", "already submitted")
			equal(t, w.row(p, key)["sha"], b)
		})
	}
}
