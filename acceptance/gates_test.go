package acceptance_test

import "testing"

func TestHumanQueueAndManualGatesAcrossPlans(t *testing.T) {
	w := fresh(t)
	w.ok("limits", "1", "1", "1")
	p := w.plan(manual("tag", "publish"), step("publish", "acme/lib"))
	q := w.plan(step("adopt", "ACME/App", "signed", "check"), step("lib2", "ACME/Lib"), manual("check"), manual("signed", "check"))
	cd := w.agent("coder", "alice", "A")
	rv := w.agent("reviewer", "bob", "B")
	worker := w.agent("coder", "newcomer", "C")
	blockers := func(p int, key string, want ...string) {
		t.Helper()
		arr := []any{}
		for _, x := range want {
			arr = append(arr, x)
		}
		equal(t, w.row(p, key)["blockers"], arr)
	}
	cd.call("claim", target(p, "publish"))
	blockers(q, "adopt", "Waiting for signed", "Waiting for check", "Active work limit")
	blockers(q, "lib2", "Active work limit", "Repository branch limit")
	blockers(p, "tag", "Waiting for publish")
	blockers(q, "check")
	blockers(q, "signed", "Waiting for check")
	worker.denied("claim", target(q, "lib2"))
	w.bad("verify-manual", id(p), "publish", "not manual")
	cd.submit(p, "publish", a)
	rv.review(p, "publish", a, true)
	w.observe(p, "publish", "pr", a, pr)
	w.observe(p, "publish", "green", a, "checks")
	blockers(p, "publish")
	blockers(q, "adopt", "Waiting for signed", "Waiting for check", "Human review queue full")
	blockers(q, "lib2", "Human review queue full", "Repository branch limit")
	w.bad("verify-manual", id(p), "tag", "not merged")
	w.bad("verify-manual", id(q), "signed", "missing prerequisite")
	w.bad("verify-manual", id(q), "check", " \t")
	worker.denied("verify-manual", target(q, "check"))
	worker.denied("claim", target(q, "check"))
	equal(t, w.row(q, "check")["state"], "queued")
	w.ok("verify-manual", id(q), "check", "human witnessed verification")
	r := w.row(q, "check")
	equal(t, r["state"], "done")
	for _, f := range []string{"coder", "provider", "sha", "pr"} {
		v, ok := r[f]
		if !ok || v != nil {
			t.Fatalf("manual %s: %#v", f, r)
		}
	}
	blockers(q, "signed")
	blockers(q, "adopt", "Waiting for signed", "Human review queue full")
	w.ok("verify-manual", id(q), "signed", "operator signature")
	blockers(q, "adopt", "Human review queue full")
	worker.denied("claim", target(q, "adopt"))
	worker.denied("claim", target(q, "lib2"))
	equal(t, w.state(p), "approved")
	equal(t, w.state(q), "approved")
	w.bad("observe", id(p), "publish", "merged", a, " ")
	w.observe(p, "publish", "merged", a, "human merged; contract verified")
	equal(t, w.state(p), "approved")
	blockers(q, "adopt")
	blockers(q, "lib2")
	blockers(p, "tag")
	worker.call("claim", target(q, "adopt"))
	blockers(q, "lib2", "Active work limit")
	w.ok("verify-manual", id(p), "tag", "v2 release exists")
	equal(t, w.state(p), "completed")
	equal(t, w.state(q), "approved")
	w.bad("verify-manual", id(p), "tag", "again")
	cd.denied("claim", target(p, "publish"))
	cd.denied("submit_patch", patch(p, "publish", b))
	log := w.log(p)
	equal(t, actions(log), []string{"proposed", "accepted", "approved", "claimed", "submitted", "reviewed", "pr", "green", "merged", "verified"})
	equal(t, log[9]["actor"], "operator")
	equal(t, log[9]["evidence"], "v2 release exists")
	equal(t, log[9]["step"], "tag")
	equal(t, decode[[]string](t, []byte(log[8]["evidence"].(string))), []string{a, "human merged; contract verified"})
}
