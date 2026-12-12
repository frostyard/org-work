package ledger_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func managedCI(t *testing.T, s *ledger.Store, p int64, actor, head, url string) int64 {
	t.Helper()
	managedClaim(t, s, p, "a", actor)
	ok(t, s.SubmitWithIdentity(ctx, p, "a", actor, "maker", "maker/fast", head))
	ok(t, s.Review(ctx, p, "a", "critic", "other", head, true, "looks good"))
	ok(t, s.Observe(ctx, p, "a", "pr", head, url, "operator", nil))
	return lastFor(t, s, p, "a").ID
}

func TestAssignmentWaitMigrationRollbackAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	ok(t, assign(s, p, "a", first, false))
	id := lastFor(t, s, p, "a").ID
	before := board(t, s)
	ok(t, s.Close())
	raw := recoveryDB(t, path)
	_, err := raw.Exec(`DROP TABLE queue_waits`)
	ok(t, err)
	r, err := ledger.OpenExistingReader(path)
	ok(t, err)
	defer r.Close()
	legacy, err := json.Marshal(board(t, r))
	ok(t, err)
	var n int
	ok(t, raw.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='queue_waits'`).Scan(&n))
	if n != 0 || strings.Contains(string(legacy), `"hold"`) || !reflect.DeepEqual(board(t, r), before) {
		t.Fatal("read-only observer changed legacy ledger")
	}
	s = store(t, path)
	if !reflect.DeepEqual(board(t, s), before) {
		t.Fatal("migration changed board")
	}
	_, err = raw.Exec(`CREATE TRIGGER fail_wait BEFORE INSERT ON events WHEN NEW.action='hold-assignment'
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END`)
	ok(t, err)
	hold := func(event int64) error {
		return s.QueueHold(ctx, p, "a", event, "hold-assignment", "cancelled", "", "", 0, "")
	}
	if err := hold(id); err == nil || !strings.Contains(err.Error(), "forced failure") {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(board(t, r), before) || lastFor(t, r, p, "a").ID != id {
		t.Fatal("partial wait despite audit failure")
	}
	_, err = raw.Exec(`DROP TRIGGER fail_wait`)
	ok(t, err)
	ok(t, assign(s, p, "b", second, false)) // watermark is step-scoped
	ok(t, hold(id))
	st := step(t, r, p, "a")
	if st.State != "assignment-held" || len(st.Blockers) == 0 || st.Hold.Reason != "cancelled" || *st.Assignment != *before.Steps[0].Assignment || st.Recovery != nil {
		t.Fatal(st)
	}
	e := lastFor(t, r, p, "a")
	var evidence struct {
		ledger.Hold
		PreviousEvent int64             `json:"previous_event"`
		Assignment    ledger.Assignment `json:"assignment"`
	}
	ok(t, json.Unmarshal([]byte(e.Evidence), &evidence))
	if e.Action != "hold-assignment" || e.Actor != "operator" || evidence.PreviousEvent != id || evidence.Assignment != *st.Assignment || evidence.Hold != *st.Hold {
		t.Fatal(e)
	}
	reject(t, hold(id))
	reject(t, hold(e.ID))
	reject(t, assign(s, p, "a", third, true))
	_, err = s.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
	reject(t, err)
	for _, q := range []string{
		`UPDATE steps SET state='coding',coder='implementer-one',provider='maker' WHERE key='a'`,
		`UPDATE assignments SET selection='{}' WHERE key='a'`,
		`DELETE FROM assignments WHERE key='a'`,
		`INSERT OR REPLACE INTO assignments VALUES(1,'a','{}')`,
	} {
		if _, err := raw.Exec(q); err == nil || !strings.Contains(err.Error(), "operator wait") {
			t.Fatal(q, err)
		}
	}
	resume := func(event int64) error { return s.QueueHold(ctx, p, "a", event, "resume-held", "retry", "", "", 0, "") }
	reject(t, resume(id))
	ok(t, s.SetLimits(ctx, 3, 2, 2))
	ok(t, assign(s, p, "b", first, true))
	busy := managedClaim(t, s, p, "b", first)
	reject(t, resume(e.ID)) // same actor busy, spare capacity
	ok(t, s.Recover(ctx, p, "b", busy, "park", "pause", ""))
	ok(t, resume(e.ID))
	reject(t, resume(e.ID))
	if got := step(t, r, p, "a"); !reflect.DeepEqual(got, before.Steps[0]) {
		t.Fatal(got)
	}
	resumed := lastFor(t, r, p, "a")
	if resumed.Actor != "operator" || resumed.Action != "resume-held" {
		t.Fatal(resumed)
	}
	ok(t, hold(resumed.ID))
	reject(t, resume(e.ID)) // same state, stale cycle
	ok(t, resume(lastFor(t, s, p, "a").ID))
	managedClaim(t, s, p, "a", first)
}

func TestWaitEligibilityAndSafetyHold(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	ok(t, assign(s, p, "a", first, false))
	id := lastFor(t, s, p, "a").ID
	reject(t, s.QueueHold(ctx, p, "a", 0, "hold-assignment", "cancelled", "", "", 0, ""))
	reject(t, s.QueueHold(ctx, p, "a", id, "hold-assignment", " ", "", "", 0, ""))
	reject(t, s.QueueHold(ctx, p, "a", id, "hold-assignment", "reason", headA, pr, 0, ""))
	reject(t, s.QueueHold(ctx, p, "a", id, "hold-assignment", "reason", "", "", p, "b"))
	reject(t, s.QueueHold(ctx, p, "a", id, "resume-held", "reason", "", "", 0, ""))
	q := plan(t, s, integrated)
	ok(t, assign(s, q, "a", first, false))
	reject(t, s.QueueHold(ctx, q, "a", lastFor(t, s, q, "a").ID, "hold-assignment", "reason", "", "", 0, ""))
	claimID := managedClaim(t, s, p, "a", first)
	ok(t, s.Recover(ctx, p, "a", claimID, "release", "stopped", ""))
	ok(t, assign(s, p, "a", second, false))
	reject(t, s.QueueHold(ctx, p, "a", lastFor(t, s, p, "a").ID, "hold-assignment", "claimed before", "", "", 0, ""))
	claimID = managedClaim(t, s, p, "a", second)
	ok(t, s.Recover(ctx, p, "a", claimID, "safety-hold", "blocked", ""))
	e := lastFor(t, s, p, "a")
	for _, action := range []string{"resume-held", "hold-assignment", "hold-ci"} {
		reject(t, s.QueueHold(ctx, p, "a", e.ID, action, "reason", "", "", 0, ""))
	}
	if st := step(t, s, p, "a"); st.Recovery.Action != "safety-hold" || st.Hold != nil || lastFor(t, s, p, "a").ID != e.ID {
		t.Fatal(st)
	}
}

func TestCIWaitResumeLimits(t *testing.T) {
	s := fresh(t)
	ok(t, s.SetLimits(ctx, 3, 2, 1))
	p, q := plan(t, s, basic), plan(t, s, basic)
	id := managedCI(t, s, p, first, headA, pr)
	ok(t, s.QueueHold(ctx, p, "a", id, "hold-ci", "upstream", headA, pr, 0, ""))
	e := lastFor(t, s, p, "a")
	resume := func() error { return s.QueueHold(ctx, p, "a", e.ID, "resume-held", "rebase", "", "", 0, "") }
	managedCI(t, s, q, second, headB, pr+"3")
	ok(t, s.SetLimits(ctx, 3, 1, 1))
	reject(t, resume()) // lowering the cap below actual branches prevents resume
	ok(t, s.SetLimits(ctx, 3, 2, 1))
	ok(t, s.Observe(ctx, q, "a", "green", headB, "ready", "operator", nil))
	reject(t, resume()) // human queue full
	ok(t, s.Observe(ctx, q, "a", "merged", headB, "confirmed", "operator", nil))
	ok(t, resume())
}

func TestAssignmentWaitClaimRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race.sqlite")
	s, other := store(t, path), store(t, path)
	p := plan(t, s, basic)
	ok(t, assign(s, p, "a", first, false))
	id := lastFor(t, s, p, "a").ID
	start := make(chan struct{})
	held, claimed := make(chan error, 1), make(chan error, 1)
	go func() { <-start; held <- s.QueueHold(ctx, p, "a", id, "hold-assignment", "stopped", "", "", 0, "") }()
	go func() {
		<-start
		_, err := other.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
		claimed <- err
	}()
	close(start)
	h, c := <-held, <-claimed
	st := step(t, s, p, "a")
	if (h == nil) == (c == nil) || (h == nil && st.State != "assignment-held") || (c == nil && st.State != "coding") || lastFor(t, s, p, "a").ID != id+1 {
		t.Fatalf("expected exactly one transition: hold=%v claim=%v state=%s", h, c, st.State)
	}
}

func TestCIWaitRemediationCapacityAndFences(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s := store(t, path)
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	p := plan(t, s, strings.TrimSuffix(basic, "]")+`,{"key":"c","repo":"Example/Lib","brief":"wait","done":"proof","deps":["a"]}]`)
	id := managedCI(t, s, p, first, headA, pr)
	original := step(t, s, p, "a")
	fix := plan(t, s, `[{"key":"a","repo":"Example/Lib","brief":"fix","done":"proof","deps":[]}]`)
	other := plan(t, s, strings.ReplaceAll(basic, "Example/Lib", "Example/Other"))
	hold := func(event int64, sha, url string, link int64, key string) error {
		return s.QueueHold(ctx, p, "a", event, "hold-ci", "upstream CI", sha, url, link, key)
	}
	for _, bad := range []struct {
		p int64
		k string
	}{{0, "a"}, {fix, ""}, {fix, "absent"}, {p, "b"}, {other, "a"}, {-1, "a"}} {
		reject(t, hold(id, headA, pr, bad.p, bad.k))
	}
	reject(t, hold(id-1, headA, pr, fix, "a"))
	reject(t, hold(id, headB, pr, fix, "a"))
	reject(t, hold(id, headA, pr+"3", fix, "a"))
	ok(t, hold(id, headA, pr, fix, "a"))
	ok(t, s.Close())
	s = store(t, path)
	e := lastFor(t, s, p, "a")
	var evidence struct {
		ledger.Hold
		PreviousEvent int64             `json:"previous_event"`
		Assignment    ledger.Assignment `json:"assignment"`
		SHA, PR       string
	}
	ok(t, json.Unmarshal([]byte(e.Evidence), &evidence))
	want := ledger.Hold{Reason: "upstream CI", FixPlan: fix, FixKey: "a"}
	if e.Action != "hold-ci" || e.Actor != "operator" || evidence.PreviousEvent != id || evidence.Assignment != *original.Assignment || evidence.SHA != headA || evidence.PR != pr || evidence.Hold != want {
		t.Fatal(e)
	}
	st := step(t, s, p, "a")
	if st.State != "ci-held" || len(st.Blockers) == 0 || *st.Hold != want || *st.Coder != first || *st.Provider != "maker" || *st.SHA != headA || *st.PR != pr || *st.Assignment != *original.Assignment {
		t.Fatal(st)
	}
	if !slices.Equal(step(t, s, p, "b").Blockers, []string{"Repository branch limit"}) || !slices.Contains(step(t, s, p, "c").Blockers, "Waiting for a") || len(step(t, s, other, "a").Blockers) != 0 {
		t.Fatal(board(t, s))
	}
	reject(t, assign(s, fix, "a", second, false))
	_, err := s.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
	reject(t, err)
	submit := func(sha string) error { return s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", sha) }
	reject(t, submit(headB))
	raw := recoveryDB(t, path)
	fenced := func() {
		t.Helper()
		reject(t, submit(headA))
		reject(t, assign(s, p, "a", third, true))
		reject(t, s.Review(ctx, p, "a", "critic", "other", headA, true, "ok"))
		for _, action := range []string{"green", "merged"} {
			reject(t, s.Observe(ctx, p, "a", action, headA, "old", "operator", nil))
		}
		var underlying string
		ok(t, raw.QueryRow(`SELECT state FROM steps WHERE plan=? AND key='a'`, p).Scan(&underlying))
		if underlying != "ci" {
			t.Fatal(underlying)
		}
		for _, q := range []string{
			`UPDATE steps SET state='ready-for-human' WHERE plan=1 AND key='a'`,
			`UPDATE steps SET state='review',sha='new' WHERE plan=1 AND key='a'`,
			`INSERT INTO events(stamp,plan,step,action,actor,evidence) VALUES('now',1,'a','green','operator','old')`,
		} {
			if _, err := raw.Exec(q); err == nil || !strings.Contains(err.Error(), "operator wait") {
				t.Fatal(q, err)
			}
		}
	}
	fenced()
	resume := func() error { return s.QueueHold(ctx, p, "a", e.ID, "resume-held", "fix merged", "", "", 0, "") }
	reject(t, resume()) // still queued
	ok(t, s.SetLimits(ctx, 1, 2, 1))
	managedCI(t, s, fix, first, headB, pr+"3") // active slot and coder released
	ok(t, s.Observe(ctx, fix, "a", "green", headB, "green", "operator", nil))
	ok(t, s.SetLimits(ctx, 2, 2, 2))
	reject(t, resume()) // ready-for-human isn't done, even with capacity
	ok(t, s.Observe(ctx, fix, "a", "merged", headB, "human merged", "operator", nil))
	if step(t, s, p, "a").State != "ci-held" {
		t.Fatal("implicit release")
	}
	busy := managedClaim(t, s, other, "a", first)
	reject(t, resume()) // actor busy
	ok(t, s.Recover(ctx, other, "a", busy, "park", "pause", ""))
	busy = managedClaim(t, s, other, "b", second)
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	reject(t, resume()) // active limit
	ok(t, s.Recover(ctx, other, "b", busy, "park", "pause", ""))
	ok(t, resume()) // branch limit 1: reuses its own branch
	reject(t, resume())
	fenced()
	if got := step(t, s, p, "a"); got.State != "ci-rework" || *got.Hold != want || *got.Assignment != *original.Assignment || *got.SHA != headA || *got.PR != pr || len(step(t, s, p, "b").Blockers) != 2 {
		t.Fatal(got)
	}
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	reject(t, assign(s, p, "b", first, false))
	_, err = raw.Exec(`UPDATE steps SET state='coding',coder='implementer-one',provider='maker' WHERE plan=1 AND key='b'`)
	reject(t, err)
	reject(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/wrong", headC))
	_, err = raw.Exec(`CREATE TRIGGER fail_submit BEFORE INSERT ON events WHEN NEW.action='submitted' BEGIN SELECT RAISE(ABORT,'failure'); END`)
	ok(t, err)
	reject(t, submit(headC))
	fenced()
	_, err = raw.Exec(`DROP TRIGGER fail_submit`)
	ok(t, err)
	ok(t, submit(headC))
	if got := step(t, s, p, "a"); got.State != "review" || got.Hold != nil || *got.SHA != headC || *got.PR != pr || *got.Assignment != *original.Assignment {
		t.Fatal(got)
	}
	reject(t, s.Observe(ctx, p, "a", "green", headC, "no review", "operator", nil))
	reject(t, s.Review(ctx, p, "a", "critic", "other", headA, true, "old"))
	ok(t, s.Review(ctx, p, "a", "critic", "other", headC, true, "fresh"))
	ok(t, s.Observe(ctx, p, "a", "pr", headC, pr, "operator", nil))
	reject(t, s.Observe(ctx, p, "a", "green", headA, "old", "operator", nil))
	ok(t, s.Observe(ctx, p, "a", "green", headC, "new", "operator", nil))
}
