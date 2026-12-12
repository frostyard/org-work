package ledger_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/org-work/internal/ledger"
)

var ctx = context.Background()
var headA = strings.Repeat("a", 40)
var headB = strings.Repeat("b", 40)
var headC = strings.Repeat("c", 40)
var revision = "https://github.com/Example/Plan/blob/" + headA + "/plan.md"

const pr = "https://github.com/Example/Lib/pull/2"
const basic = `[{"key":"a","repo":"Example/Lib","brief":"one","done":"proof","deps":[]},{"key":"b","repo":"Example/Lib","brief":"two","done":"proof","deps":[]}]`
const integrated = `[{"key":"a","repo":"Example/Lib","brief":"one","done":"proof","deps":[],"integration":{"head":"feature","base":"main","path":"proof.txt","content":"ok\n","check":"test","artifact":"proof","label":"ready"}}]`

func ok(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func reject(t *testing.T, e error) {
	t.Helper()
	if e == nil {
		t.Fatal("expected request to fail")
	}
}
func store(t *testing.T, path string) *ledger.Store {
	t.Helper()
	s, e := ledger.Open(path)
	ok(t, e)
	t.Cleanup(func() { s.Close() })
	return s
}
func fresh(t *testing.T) *ledger.Store {
	return store(t, filepath.Join(t.TempDir(), "nested", "ledger #1?.sqlite"))
}
func propose(t *testing.T, s *ledger.Store) int64 {
	t.Helper()
	id, e := s.Propose(ctx, "owner", "Plan", "why")
	ok(t, e)
	return id
}
func approval(id int64, manifest string) ledger.Approval {
	return ledger.Approval{Plan: id, Revision: revision, Manifest: json.RawMessage(manifest)}
}
func plan(t *testing.T, s *ledger.Store, manifest string) int64 {
	t.Helper()
	id := propose(t, s)
	ok(t, s.AcceptBatch(ctx, []int64{id}))
	ok(t, s.ApproveBatch(ctx, []ledger.Approval{approval(id, manifest)}))
	return id
}
func board(t *testing.T, s *ledger.Store) ledger.Board {
	t.Helper()
	b, e := s.Board(ctx)
	ok(t, e)
	return b
}
func step(t *testing.T, s *ledger.Store, p int64, k string) ledger.Step {
	t.Helper()
	for _, st := range board(t, s).Steps {
		if st.Plan == p && st.Key == k {
			return st
		}
	}
	t.Fatalf("missing step %d/%s", p, k)
	return ledger.Step{}
}
func history(t *testing.T, s *ledger.Store, p int64) []ledger.Event {
	t.Helper()
	h, e := s.History(ctx, p)
	ok(t, e)
	return h
}

func TestBatchRollback(t *testing.T) {
	s := fresh(t)
	b := board(t, s)
	if b.Plans == nil || b.Steps == nil || len(b.Plans) != 0 || len(b.Steps) != 0 || b.Limits != (ledger.Limits{ID: 1, Active: 3, Branches: 1, Human: 3}) {
		t.Fatal(b)
	}
	a, z := propose(t, s), propose(t, s)
	reject(t, s.AcceptBatch(ctx, []int64{a, a}))
	if len(history(t, s, a)) != 1 {
		t.Fatal("partial acceptance event")
	}
	ok(t, s.AcceptBatch(ctx, []int64{a}))
	batch := []ledger.Approval{approval(a, integrated), approval(z, basic)}
	reject(t, s.ApproveBatch(ctx, batch))
	b = board(t, s)
	if len(b.Steps) != 0 || b.Plans[0].Revision != nil || b.Plans[0].State != "accepted" || len(history(t, s, a)) != 2 {
		t.Fatal("first approval not rolled back", b)
	}
	ok(t, s.AcceptBatch(ctx, []int64{z}))
	for _, invalid := range []string{strings.Replace(basic, `"key":"b"`, `"key":"a"`, 1), strings.Replace(basic, `"deps":[]`, `"deps":["absent"]`, 1), strings.Replace(basic, `"deps":[]`, `"deps":["a"]`, 1), strings.Replace(integrated, "proof.txt", "bad/../proof.txt", 1)} {
		reject(t, s.ApproveBatch(ctx, []ledger.Approval{batch[0], approval(z, invalid)}))
		b = board(t, s)
		if len(b.Steps) != 0 || len(history(t, s, z)) != 2 {
			t.Fatal("invalid batch left data", b)
		}
	}
	ok(t, s.ApproveBatch(ctx, batch))
	reject(t, s.ApproveBatch(ctx, batch))
	b = board(t, s)
	if len(b.Steps) != 3 || b.Steps[0].Integration.Content != "ok\n" || b.Steps[0].Repo != "example/lib" || len(history(t, s, a)) != 3 {
		t.Fatal(b)
	}
}

func TestCompetingConnections(t *testing.T) {
	for _, tc := range []struct {
		name             string
		keys, actors     [2]string
		active, branches int
	}{
		{"same step", [2]string{"a", "a"}, [2]string{"one", "two"}, 2, 2},
		{"last active slot", [2]string{"a", "b"}, [2]string{"one", "two"}, 1, 2},
		{"last branch slot", [2]string{"a", "b"}, [2]string{"one", "two"}, 2, 1},
		{"coder busy", [2]string{"a", "b"}, [2]string{"one", "one"}, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "race.sqlite")
			ss := []*ledger.Store{store(t, path), store(t, path)}
			p := plan(t, ss[0], basic)
			ok(t, ss[0].SetLimits(ctx, tc.active, tc.branches, 4))
			start := make(chan struct{})
			type result struct {
				i int
				e error
			}
			results := make(chan result, 2)
			for i, s := range ss {
				go func() { <-start; _, e := s.Claim(ctx, p, tc.keys[i], tc.actors[i], "maker"); results <- result{i, e} }()
			}
			close(start)
			win, lose := <-results, <-results
			if win.e != nil {
				win, lose = lose, win
			}
			ok(t, win.e)
			reject(t, lose.e)
			if strings.Contains(lose.e.Error(), "locked") {
				t.Fatal("claim failed from contention instead of rechecking", lose.e)
			}
			for _, s := range ss {
				ok(t, s.Close())
			}
			reopened := store(t, path)
			id := win.i
			st, e := reopened.Claim(ctx, p, tc.keys[id], tc.actors[id], "maker")
			ok(t, e)
			if st.State != "coding" || *st.Coder != tc.actors[id] {
				t.Fatal(st)
			}
			_, e = reopened.Claim(ctx, p, tc.keys[id], tc.actors[id], "other")
			reject(t, e)
			_, e = reopened.Claim(ctx, p, tc.keys[id], "intruder", "maker")
			reject(t, e)
			if len(history(t, reopened, p)) != 4 {
				t.Fatal("expected one durable claim event")
			}
		})
	}
}
func claim(t *testing.T, s *ledger.Store, p int64, k, actor string) {
	t.Helper()
	_, e := s.Claim(ctx, p, k, actor, "maker")
	ok(t, e)
}
func TestGlobalBlockersAndManual(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	q := plan(t, s, `[{"key":"start","brief":"work","done":"ok","repo":"Example/Lib","deps":["z","f"]},{"key":"z","kind":"manual","repo":"example/lib","brief":"Z","done":"ok","deps":[]},{"key":"f","kind":"manual","repo":"example/lib","brief":"F","done":"ok","deps":[]}]`)
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	claim(t, s, p, "a", "alice")
	claim(t, s, p, "b", "bob")
	ok(t, s.Submit(ctx, p, "a", "alice", headA))
	ok(t, s.Review(ctx, p, "a", "reviewer", "checker", headA, true, "ok"))
	ok(t, s.Observe(ctx, p, "a", "pr", headA, pr, "operator", nil))
	ok(t, s.Observe(ctx, p, "a", "green", headA, "ci proof", "operator", nil))
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	want := []string{"Waiting for z", "Waiting for f", "Human review queue full", "Active work limit", "Repository branch limit"}
	if got := step(t, s, q, "start").Blockers; !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if len(step(t, s, q, "z").Blockers) != 0 || len(step(t, s, p, "a").Blockers) != 0 {
		t.Fatal("capacity blocked manual or nonqueued step")
	}
	_, e := s.Claim(ctx, q, "start", "charlie", "maker")
	reject(t, e)
	_, e = s.Claim(ctx, q, "z", "charlie", "maker")
	reject(t, e)
	reject(t, s.VerifyManual(ctx, q, "start", "proof"))
	reject(t, s.VerifyManual(ctx, q, "z", " "))
	ok(t, s.VerifyManual(ctx, q, "z", "proof"))
	ok(t, s.VerifyManual(ctx, q, "f", "proof"))
	if got := step(t, s, q, "start").Blockers; !slices.Equal(got, want[2:]) {
		t.Fatal(got)
	}
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	if got := step(t, s, q, "start").Blockers; !slices.Equal(got, []string{want[2], want[4]}) {
		t.Fatal(got)
	}
	ok(t, s.Observe(ctx, p, "a", "merged", headA, "merged by human", "operator", nil))
	claim(t, s, q, "start", "charlie")
}
func TestStaleHeadsTransitionsAndAudit(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, `[{"key":"a","brief":"build","done":"ok","repo":"example/lib","deps":[]},{"key":"verify","kind":"manual","brief":"verify","done":"ok","repo":"example/lib","deps":["a"]}]`)
	claim(t, s, p, "a", "coder")
	reject(t, s.VerifyManual(ctx, p, "verify", "proof"))
	reject(t, s.Submit(ctx, p, "a", "intruder", headA))
	reject(t, s.Submit(ctx, p, "a", "coder", "bad"))
	ok(t, s.Submit(ctx, p, "a", "coder", headA))
	ok(t, s.Submit(ctx, p, "a", "coder", headA))
	review := func(actor, provider, sha string, passed bool, n string) error {
		return s.Review(ctx, p, "a", actor, provider, sha, passed, n)
	}
	reject(t, review("coder", "alt", headA, true, "ok"))
	reject(t, review("other", "MAKER", headA, true, "ok"))
	reject(t, review("other", "alt", headA, true, "   "))
	ok(t, review("other", "alt", headA, false, "revise"))
	reject(t, s.Submit(ctx, p, "a", "coder", headA))
	ok(t, s.Submit(ctx, p, "a", "coder", headB))
	reject(t, review("other", "alt", headA, true, "stale"))
	ok(t, review("other", "alt", headB, true, "looks good"))
	obs := func(action, sha, evidence string) error {
		return s.Observe(ctx, p, "a", action, sha, evidence, "operator", nil)
	}
	for _, url := range []string{pr + "/", pr + "?diff=1", strings.Replace(pr, "/2", "/02", 1), strings.Replace(pr, "Lib", "Lib2", 1)} {
		reject(t, obs("pr", headB, url))
	}
	ok(t, obs("pr", headB, pr))
	reject(t, obs("green", headA, "stale"))
	reject(t, obs("green", headB, "\t"))
	ok(t, obs("green", headB, "passed"))
	ok(t, s.Submit(ctx, p, "a", "coder", headB))
	ok(t, s.Submit(ctx, p, "a", "coder", headC))
	reject(t, obs("merged", headB, "stale"))
	row := step(t, s, p, "a")
	if row.State != "review" || *row.PR != pr {
		t.Fatal(row)
	}
	ok(t, review("other", "alt", headC, true, "rechecked"))
	reject(t, obs("pr", headC, strings.ToLower(pr)))
	ok(t, obs("pr", headC, pr))
	ok(t, obs("green", headC, "verified"))
	ok(t, obs("merged", headC, "proof"))
	reject(t, s.Submit(ctx, p, "a", "coder", headA))
	_, e := s.Claim(ctx, p, "a", "coder", "maker")
	reject(t, e)
	if board(t, s).Plans[0].State != "approved" {
		t.Fatal("early completion")
	}
	ok(t, s.VerifyManual(ctx, p, "verify", "checked"))
	reject(t, s.VerifyManual(ctx, p, "verify", "checked"))
	if board(t, s).Plans[0].State != "completed" {
		t.Fatal("plan did not complete")
	}
	h := history(t, s, p)
	expected := strings.Fields("proposed accepted approved claimed submitted coding submitted reviewed pr green submitted reviewed pr green merged verified")
	var actions []string
	for i, e := range h {
		actions = append(actions, e.Action)
		if e.Plan != p || i > 0 && h[i-1].ID >= e.ID {
			t.Fatal(e)
		}
		stamp, err := time.Parse(time.RFC3339Nano, e.Stamp)
		ok(t, err)
		if stamp.Location() != time.UTC {
			t.Fatal(stamp)
		}
	}
	if !reflect.DeepEqual(actions, expected) {
		t.Fatal(actions)
	}
	if h[0].Evidence != "why" || h[1].Evidence != "" || h[2].Evidence != revision || h[3].Evidence != "maker" || h[4].Evidence != headA || h[15].Evidence != "checked" || h[15].Actor != "operator" || h[5].Actor != "other" || h[2].Step != nil || *h[5].Step != "a" {
		t.Fatal(h)
	}
	for i, want := range map[int][]string{5: {"alt", headA, "revise"}, 8: {headB, pr}, 14: {headC, "proof"}} {
		var got []string
		ok(t, json.Unmarshal([]byte(h[i].Evidence), &got))
		if !slices.Equal(got, want) {
			t.Fatal(got)
		}
	}
}
func TestIntegratedObservationCAS(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, integrated)
	claim(t, s, p, "a", "coder")
	ok(t, s.Submit(ctx, p, "a", "coder", headA))
	ok(t, s.Review(ctx, p, "a", "critic", "checker", headA, true, "ok"))
	a := step(t, s, p, "a")
	reject(t, s.Observe(ctx, p, "a", "pr", headA, pr, "operator", nil))
	ok(t, s.Submit(ctx, p, "a", "coder", headB))
	ok(t, s.Review(ctx, p, "a", "critic", "checker", headB, true, "ok"))
	reject(t, s.Observe(ctx, p, "a", "pr", headB, pr, "coordinator", &a))
	b := step(t, s, p, "a")
	ok(t, s.Observe(ctx, p, "a", "pr", headB, pr, "coordinator", &b))
	reject(t, s.Observe(ctx, p, "a", "green", headB, "proof", "coordinator", &b))
	ci := step(t, s, p, "a")
	unbound := ci
	unbound.PR = nil
	reject(t, s.Observe(ctx, p, "a", "green", headB, "proof", "coordinator", &unbound))
	reject(t, s.Observe(ctx, p, "a", "green", headB, "proof", "operator", nil))
	ok(t, s.Observe(ctx, p, "a", "green", headB, "proof", "coordinator", &ci))
	if e := history(t, s, p); e[len(e)-1].Actor != "coordinator" {
		t.Fatal(e)
	}
}
