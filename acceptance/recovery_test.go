package acceptance_test

import (
	"bytes"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Both sessions have completed MCP initialization before either claim is sent.
func raceClaims(t *testing.T, p int, peers [2]*peer, keys [2]string) (int, obj) {
	t.Helper()
	type reply struct {
		i   int
		r   *mcp.CallToolResult
		err error
	}
	start := make(chan struct{})
	out := make(chan reply, 2)
	for i, s := range peers {
		go func() { <-start; r, err := s.request("claim", target(p, keys[i])); out <- reply{i, r, err} }()
	}
	close(start)
	winner := -1
	var assignment obj
	for range 2 {
		r := <-out
		if rejected(t, "claim", r.r, r.err) {
			continue
		}
		if winner != -1 {
			t.Fatal("both claims succeeded")
		}
		winner = r.i
		assignment = value(t, r.r).(obj)
	}
	if winner < 0 {
		t.Fatal("neither concurrent claim succeeded")
	}
	return winner, assignment
}
func TestConcurrentClaimAndProcessRecovery(t *testing.T) {
	w := fresh(t)
	p := w.plan(step("lib", "acme/lib"), step("app", "acme/app"))
	names := [2]string{"alice", "bob"}
	providers := [2]string{"P", "Q"}
	peers := [2]*peer{w.agent("coder", names[0], providers[0]), w.agent("coder", names[1], providers[1])}
	i, claimed := raceClaims(t, p, peers, [2]string{"lib", "lib"})
	equal(t, claimed["coder"], names[i])
	equal(t, claimed["provider"], providers[i])
	equal(t, claimed["state"], "coding")
	// Even though app is eligible, a coder cannot hold two coding assignments.
	equal(t, w.row(p, "app")["blockers"], []any{})
	peers[i].denied("claim", target(p, "app"))
	w.ok("limits", "1", "1", "1")
	peers[i].close()
	log := w.log(p)
	equal(t, actions(log), []string{"proposed", "accepted", "approved", "claimed"})
	equal(t, log[3]["actor"], names[i])
	equal(t, log[3]["evidence"], providers[i])
	peers[1-i].denied("claim", target(p, "lib"))
	peers[1-i].denied("submit_patch", patch(p, "lib", a))
	peers[1-i].call("board", nil)
	w.agent("coder", names[i], "unbound").denied("claim", target(p, "lib"))
	again := w.agent("coder", names[i], providers[i])
	equal(t, again.call("claim", target(p, "lib")), claimed)
	equal(t, w.log(p), log)
	again.submit(p, "lib", a)
	row := again.call("claim", target(p, "lib")).(obj)
	equal(t, row["state"], "review")
	equal(t, row["sha"], a)
	equal(t, actions(w.log(p)), append(actions(log), "submitted"))
}
func TestConcurrentDifferentClaimsRespectLastSlot(t *testing.T) {
	for _, tc := range []struct{ name, other, active, branches, blocker string }{{"active", "acme/app", "1", "2", "Active work limit"}, {"repository", "ACME/Lib", "2", "1", "Repository branch limit"}} {
		t.Run(tc.name, func(t *testing.T) {
			w := fresh(t)
			p := w.plan(step("a", "acme/lib"), step("b", tc.other))
			w.ok("limits", tc.active, tc.branches, "3")
			peers := [2]*peer{w.agent("coder", "alice", "P"), w.agent("coder", "bob", "Q")}
			keys := [2]string{"a", "b"}
			i, _ := raceClaims(t, p, peers, keys)
			loser := w.row(p, keys[1-i])
			equal(t, loser["state"], "queued")
			equal(t, loser["coder"], nil)
			equal(t, loser["blockers"], []any{tc.blocker})
			equal(t, actions(w.log(p)), []string{"proposed", "accepted", "approved", "claimed"})
			peers[1-i].denied("claim", target(p, keys[1-i]))
		})
	}
}

// Each wake is a new OS process. Compare all fields against the board, not
// just IDs, and independently assert which heads should be present and in order.
func wake(w *world, heads ...string) {
	w.t.Helper()
	rows := []obj{}
	got := []string{}
	for _, r := range w.board().Steps {
		if r["state"] == "ci" {
			rows = append(rows, r)
			got = append(got, r["sha"].(string))
		}
	}
	equal(w.t, got, append([]string{}, heads...))
	data := w.cli(true, "ci-wake")
	if bytes.Contains(bytes.TrimSpace(data), []byte("\n")) {
		w.t.Fatalf("ci-wake must emit one JSON line: %q", data)
	}
	items := make([]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, row)
	}
	equal(w.t, decode[obj](w.t, data), obj{"wakeAgent": len(heads) > 0, "steps": items})
}

func TestSHAReviewCIWakeAndRebinding(t *testing.T) {
	w := fresh(t)
	p := w.plan(step("lib", "acme/lib"))
	cd := w.agent("coder", "alice", "Provider-X")
	rv := w.agent("reviewer", "bob", "Provider-Y")
	coord := w.agent("coordinator", "sync", "")
	key := "lib"
	cd.call("claim", target(p, key))
	cd.submit(p, key, a)
	w.agent("reviewer", "alice", "Other").denied("review", review(p, key, a, true))
	w.agent("reviewer", "independent", "pROVIDER-x").denied("review", review(p, key, a, true))
	blank := review(p, key, a, true)
	blank["notes"] = " "
	rv.denied("review", blank)
	rv.review(p, key, a, false)
	cd.denied("submit_patch", patch(p, key, a))
	equal(t, w.row(p, key)["state"], "coding")
	cd.submit(p, key, b)
	rv.denied("review", review(p, key, a, true))
	rv.review(p, key, b, true)
	for _, url := range []string{"https://github.com/other/lib/pull/12", "https://github.com/acme/lib/pull/01", " "} {
		w.bad("observe", id(p), key, "pr", b, url)
	}
	w.observe(p, key, "pr", b, pr)
	w.bad("observe", id(p), key, "green", a, "stale CI")
	cd.submit(p, key, b)
	history := w.log(p)
	wake(w, b)
	cd.close()
	rv.close()
	cd = w.agent("coder", "alice", "Provider-X")
	rv = w.agent("reviewer", "bob", "Provider-Y")
	wake(w, b)
	equal(t, w.log(p), history)
	equal(t, coord.call("due_work", nil), []any{})
	cd.submit(p, key, c)
	wake(w)
	equal(t, w.row(p, key)["pr"], pr)
	w.bad("observe", id(p), key, "green", b, "superseded CI")
	rv.denied("review", review(p, key, b, true))
	rv.review(p, key, c, true)
	w.bad("observe", id(p), key, "pr", c, "https://github.com/acme/lib/pull/77")
	w.observe(p, key, "pr", c, pr)
	wake(w, c)
	w.bad("observe", id(p), key, "green", b, "stale")
	w.bad("observe", id(p), key, "green", c, " ")
	w.observe(p, key, "green", c, "checks passed")
	wake(w)
	cd.submit(p, key, c)
	equal(t, w.row(p, key)["state"], "ready-for-human")
	equal(t, w.state(p), "approved")
	w.bad("observe", id(p), key, "merged", b, "old head")
	log := w.log(p)
	equal(t, actions(log), []string{"proposed", "accepted", "approved", "claimed", "submitted", "coding", "submitted", "reviewed", "pr", "submitted", "reviewed", "pr", "green"})
	for _, rec := range []struct {
		index   int
		actor   string
		payload []string
	}{{5, "bob", []string{"Provider-Y", a, "independent checks"}}, {7, "bob", []string{"Provider-Y", b, "independent checks"}}, {8, "operator", []string{b, pr}}, {12, "operator", []string{c, "checks passed"}}} {
		e := log[rec.index]
		equal(t, e["actor"], rec.actor)
		equal(t, decode[[]string](t, []byte(e["evidence"].(string))), rec.payload)
	}
	// A ready patch can change too. A merge for the previously green patch is unsafe.
	cd.submit(p, key, a)
	equal(t, w.row(p, key)["state"], "review")
	equal(t, w.row(p, key)["pr"], pr)
	w.bad("observe", id(p), key, "merged", c, "superseded")
	equal(t, w.state(p), "approved")
}

func TestWakeSelectsEveryCIInBoardOrder(t *testing.T) {
	w := fresh(t)
	w.ok("limits", "4", "4", "4")
	p := w.plan(step("z", "acme/lib"), step("a", "acme/lib"), integrated("waiting"))
	q := w.plan(step("a", "acme/lib"))
	cd := w.agent("coder", "alice", "A")
	rv := w.agent("reviewer", "bob", "B")
	for _, x := range []struct {
		plan          int
		key, sha, url string
	}{{q, "a", c, pr}, {p, "z", b, "https://github.com/acme/lib/pull/13"}, {p, "a", a, "https://github.com/acme/lib/pull/14"}} {
		cd.call("claim", target(x.plan, x.key))
		cd.submit(x.plan, x.key, x.sha)
		rv.review(x.plan, x.key, x.sha, true)
		w.observe(x.plan, x.key, "pr", x.sha, x.url)
	}
	wake(w, a, b, c)
	w.observe(p, "z", "green", b, "passed")
	wake(w, a, c)
}
