package acceptance_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestApprovalIsHumanPinnedAndAtomic(t *testing.T) {
	w := fresh(t)
	equal(t, w.board(), snapshot{Plans: []obj{}, Steps: []obj{}, Limits: obj{"id": 1., "active": 3., "branches": 1., "human": 3.}})
	w.bad("propose", " ", "evidence")
	w.bad("propose", "title", " ")
	p := w.propose()
	good := []obj{step("ship", "ACME/App", "build"), integrated("build")}
	file := w.file(good)
	w.bad("approve", id(p), revision, file)
	equal(t, w.state(p), "proposed")
	equal(t, actions(w.log(p)), []string{"proposed"})
	w.ok("accept", id(p))
	before := w.board()
	history := w.log(p)
	invalid := integrated("bad")
	invalid["integration"].(obj)["path"] = "a/../contract.txt"
	extra := integrated("extra")
	extra["integration"].(obj)["unexpected"] = "field"
	for name, manifest := range map[string][]obj{
		"empty": {}, "duplicate": {good[1], good[1]}, "unknown": {good[1], step("next", "acme/app", "missing")}, "cycle": {step("one", "acme/lib", "two"), step("two", "acme/app", "one")}, "unsafe integration path": {good[1], invalid}, "extra integration field": {good[1], extra},
	} {
		t.Run(name, func(t *testing.T) {
			w := &world{t, w.dir, w.db}
			w.bad("approve", id(p), revision, w.file(manifest))
			equal(t, w.board(), before)
			equal(t, w.log(p), history)
		})
	}
	w.bad("approve", id(p), strings.Replace(revision, "0123456789abcdef0123456789abcdef01234567", "main", 1), file)
	equal(t, w.board(), before)
	equal(t, w.log(p), history)
	w.ok("approve", id(p), revision, file)
	equal(t, w.state(p), "approved")
	equal(t, w.board().Plans[0]["revision"], revision)
	equal(t, w.board().Steps[0]["key"], "build")
	equal(t, w.row(p, "ship")["repo"], "acme/app")
	equal(t, w.row(p, "ship")["blockers"], []any{"Waiting for build"})
	equal(t, w.row(p, "build")["integration"], good[1]["integration"])
	w.bad("approve", id(p), revision, file)
	log := w.log(p)
	equal(t, actions(log), []string{"proposed", "accepted", "approved"})
	for i, e := range log {
		equal(t, e["actor"], "operator")
		equal(t, e["step"], nil)
		equal(t, e["evidence"], []string{"design reviewed", "", revision}[i])
	}
}

func TestRoleCapabilitiesAndIdentity(t *testing.T) {
	w := fresh(t)
	w.board()
	for _, args := range [][]string{{"--role", "coder", "--actor", "alice"}, {"--role", "reviewer", "--provider", "q"}, {"--role", "owner"}, {"--role", "coordinator"}, {"--role", "admin", "--actor", "root"}} {
		w.bad(append([]string{"mcp"}, args...)...)
	}
	owner := w.agent("owner", "planner", "")
	coder := w.agent("coder", "alice", "P")
	rev := w.agent("reviewer", "bob", "Q")
	coord := w.agent("coordinator", "sync", "")
	observer := w.agent("", "", "")
	for _, tc := range []struct {
		s     *peer
		names []string
	}{{observer, nil}, {owner, []string{"propose"}}, {coder, []string{"claim", "step_context", "submit_patch"}}, {rev, []string{"review", "review_blocked", "step_context"}}, {coord, []string{"due_work", "reconcile_step"}}} {
		var got []string
		for tool, err := range tc.s.session.Tools(t.Context(), nil) {
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, tool.Name)
			raw, err := json.Marshal(tool.InputSchema)
			if err != nil {
				t.Fatal(err)
			}
			var schema struct {
				Properties map[string]any `json:"properties"`
			}
			if err := json.Unmarshal(raw, &schema); err != nil {
				t.Fatal(err)
			}
			for _, hidden := range []string{"actor", "provider", "role"} {
				if _, ok := schema.Properties[hidden]; ok {
					t.Fatalf("%s exposes caller-supplied %s", tool.Name, hidden)
				}
			}
		}
		want := append([]string{"board"}, tc.names...)
		sort.Strings(got)
		sort.Strings(want)
		equal(t, got, want)
		equal(t, tc.s.call("board", nil), decode[obj](t, w.cli(true, "board")))
	}
	p := int(owner.call("propose", obj{"title": "Contract", "evidence": "plan"}).(float64))
	equal(t, w.log(p)[0]["actor"], "planner")
	for _, s := range []*peer{observer, owner, coder, rev, coord} {
		s.denied("accept", obj{"plan": p})
	}
	equal(t, w.state(p), "proposed")
	observer.denied("reconcile_step", target(p, "build"))
	owner.denied("claim", target(p, "build"))
	w.ok("accept", id(p))
	w.ok("approve", id(p), revision, w.file([]obj{integrated("build"), step("local", "acme/app")}))
	equal(t, coord.call("due_work", nil), []any{})
	equal(t, coord.call("reconcile_step", target(p, "build")).(obj)["status"], "waiting")
	equal(t, coord.call("reconcile_step", target(p, "local")).(obj)["status"], "blocked")
	coord.denied("reconcile_step", target(p, "absent"))
	for _, f := range []string{"actor", "provider"} {
		forged := target(p, "build")
		forged[f] = "impersonated"
		coder.denied("claim", forged)
	}
	claimed := coder.call("claim", target(p, "build")).(obj)
	expected := w.row(p, "build")
	delete(expected, "blockers")
	delete(expected, "integration")
	expected["deps"] = "[]"
	equal(t, claimed, expected)
	equal(t, claimed["coder"], "alice")
	equal(t, claimed["provider"], "P")
	coder.submit(p, "build", a)
	forged := review(p, "build", a, true)
	forged["actor"] = "someone"
	rev.denied("review", forged)
	forged = review(p, "build", a, true)
	forged["passed"] = "true"
	rev.denied("review", forged)
	rev.review(p, "build", a, true)
	equal(t, coord.call("due_work", nil), []any{w.row(p, "build")})
	before := w.log(p)
	w.bad("observe", id(p), "build", "pr", a, pr)
	equal(t, w.log(p), before)
	equal(t, w.row(p, "build")["state"], "reviewed")
	equal(t, w.row(p, "build")["pr"], nil)
}

func TestOptionalSampleImport(t *testing.T) {
	path := filepath.Join("..", "examples", "frostui-phase-1.json")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		t.Skip("optional 13-step sample not distributed")
	} else if err != nil {
		t.Fatal(err)
	}
	w := fresh(t)
	p := w.propose()
	w.ok("accept", id(p))
	w.ok("approve", id(p), revision, path)
	rows := w.board().Steps
	equal(t, len(rows), 13)
	var keys []string
	for _, r := range rows {
		equal(t, r["state"], "queued")
		keys = append(keys, r["key"].(string))
	}
	if !slices.IsSorted(keys) {
		t.Fatal("sample board is not in key order")
	}
}
