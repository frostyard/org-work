package ledger_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func assign(s *ledger.Store, p int64, k, actor string, replace bool) error {
	return s.Assign(ctx, p, k, "dispatcher", actor, "maker", "maker/fast", "fits the step", replace)
}

func TestAssignmentLifecycle(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s := store(t, path)
	p := propose(t, s)
	reject(t, assign(s, p, "a", "one", false))
	ok(t, s.AcceptBatch(ctx, []int64{p}))
	reject(t, assign(s, p, "a", "one", false))
	ok(t, s.ApproveBatch(ctx, []ledger.Approval{approval(p, basic)}))
	for _, args := range [][5]string{
		{" ", "one", "maker", "maker/fast", "why"},
		{"by", "\t", "maker", "maker/fast", "why"},
		{"by", "one", "", "/fast", "why"},
		{"by", "one", "maker", "other/fast", "why"},
		{"by", "one", "maker", "maker/ ", "why"},
		{"by", "one", "maker", "maker/fast", " "},
	} {
		reject(t, s.Assign(ctx, p, "a", args[0], args[1], args[2], args[3], args[4], false))
	}
	ok(t, assign(s, p, "a", "one", false))
	ok(t, assign(s, p, "a", "one", false))
	ok(t, assign(s, p, "a", "one", true))
	reject(t, assign(s, p, "a", "two", false))
	reject(t, s.Assign(ctx, p, "a", "dispatcher", "one", "maker", "maker/fast", "different reason", false))
	reject(t, s.Assign(ctx, p, "a", "other", "one", "maker", "maker/fast", "fits the step", false))
	ok(t, assign(s, p, "a", "two", true))
	ok(t, s.Close())
	s = store(t, path)
	r, err := ledger.OpenReader(path)
	ok(t, err)
	defer r.Close()
	selected := ledger.Assignment{Actor: "two", Provider: "maker", Model: "maker/fast", Reason: "fits the step", AssignedBy: "dispatcher"}
	st := step(t, r, p, "a")
	if st.Assignment == nil || *st.Assignment != selected || st.State != "queued" || st.Provider != nil || st.Coder != nil {
		t.Fatalf("incorrect queued selection %+v", st)
	}
	bad := [][3]string{{"one", "maker", "maker/fast"}, {"two", "other", "maker/fast"}, {"two", "maker", "maker/slow"}, {"two", "maker", ""}}
	claimAs := func(a [3]string) error { _, e := s.ClaimWithModel(ctx, p, "a", a[0], a[1], a[2]); return e }
	for _, a := range bad {
		reject(t, claimAs(a))
	}
	_, err = s.Claim(ctx, p, "a", "two", "maker")
	reject(t, err)
	for i := 0; i < 2; i++ {
		got, err := s.ClaimWithModel(ctx, p, "a", "two", "maker", "maker/fast")
		ok(t, err)
		if got.Assignment == nil || *got.Assignment != selected || got.State != "coding" {
			t.Fatal(got)
		}
	}
	reject(t, assign(s, p, "a", "one", true))
	ok(t, s.SubmitWithIdentity(ctx, p, "a", "two", "maker", "maker/fast", headA))
	ok(t, s.SubmitWithIdentity(ctx, p, "a", "two", "maker", "maker/fast", headA))
	for _, a := range bad {
		reject(t, claimAs(a)) // cannot bypass the check through recovery or same-SHA replay
		reject(t, s.SubmitWithIdentity(ctx, p, "a", a[0], a[1], a[2], headA))
	}
	reject(t, s.Submit(ctx, p, "a", "two", headA))
	h := history(t, s, p)
	var actions []string
	for _, e := range h {
		actions = append(actions, e.Action)
	}
	if !slices.Equal(actions, strings.Fields("proposed accepted approved assigned reassigned claimed submitted")) {
		t.Fatal(actions)
	}
	for i, actor := range []string{"one", "two"} {
		e := h[3+i]
		var a ledger.Assignment
		ok(t, json.Unmarshal([]byte(e.Evidence), &a))
		want := selected
		want.Actor = actor
		if a != want || e.Actor != "dispatcher" || e.Step == nil || *e.Step != "a" {
			t.Fatal(e)
		}
	}
}

func TestPreMigrationBoardAndManagedPolicy(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	claim(t, s, p, "a", "old")
	ok(t, s.Close())
	// Restore the old on-disk shape, including real approved and bound rows.
	raw, err := sql.Open("sqlite", path)
	ok(t, err)
	defer raw.Close()
	_, err = raw.Exec(`DROP TABLE assignments; DROP TABLE assignment_policy`)
	ok(t, err)
	r, err := ledger.OpenReader(path)
	ok(t, err)
	defer r.Close()
	b := board(t, r)
	if len(b.Steps) != 2 || b.Steps[0].Assignment != nil || *b.Steps[0].Coder != "old" {
		t.Fatal(b)
	}
	data, err := json.Marshal(b)
	ok(t, err)
	if strings.Contains(string(data), `"assignment"`) {
		t.Fatal("unexpected change to legacy wire shape")
	}
	var n int
	ok(t, raw.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name IN ('assignments','assignment_policy')`).Scan(&n))
	if n != 0 {
		t.Fatal("observer migrated schema")
	}
	s = store(t, path)
	q := plan(t, s, strings.ReplaceAll(basic, "Example/Lib", "Example/Other"))
	claim(t, s, q, "a", "another") // migration alone did not change policy
	ok(t, s.RequireAssignments(ctx))
	ok(t, s.RequireAssignments(ctx))
	ok(t, s.Close())
	s = store(t, path)
	claim(t, s, p, "a", "old") // original binding can finish without a fictitious model
	_, err = s.ClaimWithModel(ctx, p, "a", "old", "other", "other/v1")
	reject(t, err)
	reject(t, s.SubmitWithIdentity(ctx, p, "a", "old", "other", "other/v1", headA))
	ok(t, s.Submit(ctx, p, "a", "old", headA))
	ok(t, s.SetLimits(ctx, 9, 9, 9))
	_, err = s.Claim(ctx, p, "b", "new", "maker")
	reject(t, err)
	_, err = s.ClaimWithModel(ctx, p, "b", "new", "maker", "maker/fast")
	reject(t, err)
	ok(t, assign(s, p, "b", "new", false))
	if st := step(t, r, p, "b"); st.Assignment == nil || st.Assignment.Actor != "new" {
		t.Fatal("existing reader did not see migrated assignment", st)
	}
	_, err = s.ClaimWithModel(ctx, p, "b", "new", "maker", "maker/fast")
	ok(t, err)
}

func TestAssignmentGates(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	q := plan(t, s, `[{"key":"dep","repo":"Example/Other","kind":"manual","brief":"sign","done":"ok","deps":[]},{"key":"work","repo":"Example/Other","brief":"fix","done":"ok","deps":["dep"]}]`)
	reject(t, assign(s, q, "dep", "one", false))
	reject(t, assign(s, q, "work", "one", false))
	ok(t, s.VerifyManual(ctx, q, "dep", "ok"))
	ok(t, assign(s, p, "b", "two", false)) // selection does not reserve capacity
	claim(t, s, p, "a", "one")
	reject(t, assign(s, p, "b", "three", true))   // branch cap
	reject(t, assign(s, q, "work", "one", false)) // coder busy
	_, err := s.ClaimWithModel(ctx, p, "b", "two", "maker", "maker/fast")
	reject(t, err) // claim rechecks capacity after selection
	ok(t, s.SetLimits(ctx, 1, 2, 1))
	reject(t, assign(s, q, "work", "three", false)) // active cap
	ok(t, s.Submit(ctx, p, "a", "one", headA))
	ok(t, s.Review(ctx, p, "a", "critic", "checker", headA, true, "ok"))
	ok(t, s.Observe(ctx, p, "a", "pr", headA, pr, "operator", nil))
	ok(t, s.Observe(ctx, p, "a", "green", headA, "ok", "operator", nil))
	reject(t, assign(s, q, "work", "three", false)) // human queue cap
	ok(t, s.Observe(ctx, p, "a", "merged", headA, "ok", "operator", nil))
	ok(t, assign(s, q, "work", "three", false))
}

func TestAssignmentRaces(t *testing.T) {
	for _, replaceVsClaim := range []bool{false, true} {
		name := "conflicting first selections"
		if replaceVsClaim {
			name = "replace versus claim"
		}
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "race.sqlite")
			s, other := store(t, path), store(t, path)
			p := plan(t, s, basic)
			if replaceVsClaim {
				ok(t, assign(s, p, "a", "one", false))
			}
			start := make(chan struct{})
			first, second := make(chan error, 1), make(chan error, 1)
			go func() {
				<-start
				if replaceVsClaim {
					_, err := s.ClaimWithModel(ctx, p, "a", "one", "maker", "maker/fast")
					first <- err
				} else {
					first <- assign(s, p, "a", "one", false)
				}
			}()
			go func() { <-start; second <- assign(other, p, "a", "two", replaceVsClaim) }()
			close(start)
			err1, err2 := <-first, <-second
			if (err1 == nil) == (err2 == nil) {
				t.Fatalf("expected one winner: %v, %v", err1, err2)
			}
			wantActor, wantState, wantAction := "two", "queued", "assigned"
			if err1 == nil {
				wantActor = "one"
			}
			if replaceVsClaim {
				wantAction = "reassigned"
				if err1 == nil {
					wantAction, wantState = "claimed", "coding"
				}
			}
			for _, err := range []error{err1, err2} {
				if err != nil && strings.Contains(err.Error(), "locked") {
					t.Fatal(err)
				}
			}
			st := step(t, s, p, "a")
			h := history(t, s, p)
			count := 4
			if replaceVsClaim {
				count++
			}
			if st.Assignment == nil || st.Assignment.Actor != wantActor || st.State != wantState || len(h) != count || h[len(h)-1].Action != wantAction {
				t.Fatal(st, h)
			}
		})
	}
}
