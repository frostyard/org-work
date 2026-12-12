package ledger_test

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

const (
	first  = "implementer-one"
	second = "implementer-two"
	third  = "implementer-three"
)

func lastFor(t *testing.T, s *ledger.Store, p int64, k string) ledger.Event {
	t.Helper()
	h := history(t, s, p)
	for i := len(h) - 1; i >= 0; i-- {
		if h[i].Step != nil && *h[i].Step == k {
			return h[i]
		}
	}
	t.Fatal("no event for step", k)
	return ledger.Event{}
}

func managedClaim(t *testing.T, s *ledger.Store, p int64, k, actor string) int64 {
	t.Helper()
	ok(t, assign(s, p, k, actor, false))
	_, err := s.ClaimWithModel(ctx, p, k, actor, "maker", "maker/fast")
	ok(t, err)
	return lastFor(t, s, p, k).ID
}

func recoveryDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	raw, err := sql.Open("sqlite", path)
	ok(t, err)
	t.Cleanup(func() { raw.Close() })
	return raw
}

func TestRecoveryCapacityAndAudit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s := store(t, path)
	ok(t, s.RequireAssignments(ctx))
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	p := plan(t, s, strings.TrimSuffix(basic, "]")+`,{"key":"c","repo":"Example/Lib","brief":"wait","done":"proof","deps":["a"]}]`)
	id := managedClaim(t, s, p, "a", first)
	prev := *step(t, s, p, "a").Assignment
	if len(step(t, s, p, "b").Blockers) != 2 {
		t.Fatal("expected active and branch limits")
	}
	ok(t, s.Recover(ctx, p, "a", id, "park", "pause", ""))
	r, err := ledger.OpenExistingReader(path)
	ok(t, err)
	defer r.Close()
	st := step(t, r, p, "a")
	want := ledger.Recovery{Action: "park", Reason: "pause", Previous: prev, Retired: []string{first}}
	if st.State != "parked" || len(st.Blockers) == 0 || st.Assignment != nil || st.Coder != nil || st.Provider != nil || !reflect.DeepEqual(st.Recovery, &want) {
		t.Fatal(st)
	}
	e := lastFor(t, r, p, "a")
	var evidence struct {
		ledger.Recovery
		PreviousEvent int64 `json:"previous_event"`
	}
	ok(t, json.Unmarshal([]byte(e.Evidence), &evidence))
	if e.Action != "parked" || e.Actor != "operator" || evidence.PreviousEvent != id || !reflect.DeepEqual(evidence.Recovery, want) {
		t.Fatal(e)
	}
	if len(step(t, r, p, "b").Blockers) != 0 || !slices.Equal(step(t, r, p, "c").Blockers, []string{"Waiting for a"}) {
		t.Fatal(board(t, r))
	}
	reject(t, assign(s, p, "c", second, false))
	managedClaim(t, s, p, "b", first) // retired only on a; later event for b does not invalidate a
	ok(t, s.Recover(ctx, p, "a", e.ID, "release", "resume", ""))
	st = step(t, r, p, "a")
	if st.State != "queued" || len(st.Blockers) != 2 || st.Recovery.Previous != prev || st.Assignment != nil || lastFor(t, s, p, "a").Action != "released" {
		t.Fatal(st)
	}
	reject(t, assign(s, p, "a", second, false)) // release did not reserve capacity
}

func TestRecoveryReassignmentAndReplay(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	id := managedClaim(t, s, p, "a", first)
	for _, target := range []string{"", first, "wrong", "implementer-", "implementer-X", "implementer-a/b", "implementer-" + strings.Repeat("x", 20)} {
		reject(t, s.Recover(ctx, p, "a", id, "reassign", "retry", target))
	}
	reject(t, s.Recover(ctx, p, "a", 0, "park", "pause", ""))
	reject(t, s.Recover(ctx, p, "a", id-1, "park", "pause", ""))
	reject(t, s.Recover(ctx, p, "a", id, "park", " \t", ""))
	reject(t, s.Recover(ctx, p, "a", id, "release", "reason", second))
	reject(t, s.Recover(ctx, p, "a", id, "drop", "reason", ""))
	ok(t, s.Recover(ctx, p, "a", id, "park", "pause", ""))
	park := lastFor(t, s, p, "a").ID
	reject(t, s.Recover(ctx, p, "a", park, "park", "again", ""))
	reject(t, s.Recover(ctx, p, "a", park, "reassign", "retry", first))
	ok(t, s.Recover(ctx, p, "a", park, "reassign", "retry", second))
	reject(t, s.Recover(ctx, p, "a", park, "reassign", "retry", second))
	ok(t, s.Close())
	s = store(t, path)
	st := step(t, s, p, "a")
	e := lastFor(t, s, p, "a")
	if st.State != "queued" || st.Assignment != nil || st.Recovery.Preferred != second || e.Action != "reassignment-requested" || !strings.Contains(e.Evidence, second) {
		t.Fatal(st, e)
	}
	reject(t, s.Recover(ctx, p, "a", e.ID, "release", "reset", ""))
	// Even with global assignment policy off, every recovery needs a fresh selection.
	_, err := s.ClaimWithModel(ctx, p, "a", second, "maker", "maker/fast")
	reject(t, err)
	reject(t, assign(s, p, "a", third, false))
	ok(t, assign(s, p, "a", second, false))
	reject(t, assign(s, p, "a", third, true))
	_, err = s.ClaimWithModel(ctx, p, "a", second, "maker", "maker/other")
	reject(t, err)
	id2 := managedClaim(t, s, p, "a", second)
	reject(t, s.Recover(ctx, p, "a", id, "release", "stale claim", ""))
	reject(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
	ok(t, s.Recover(ctx, p, "a", id2, "park", "pause again", ""))
	reject(t, s.Recover(ctx, p, "a", park, "release", "stale park", ""))
	park2 := lastFor(t, s, p, "a").ID
	ok(t, s.Recover(ctx, p, "a", park2, "release", "resume", ""))
	st = step(t, s, p, "a")
	if !slices.Equal(st.Recovery.Retired, []string{first, second}) || st.Recovery.Preferred != "" || st.Recovery.Previous.Actor != second {
		t.Fatal(st.Recovery)
	}
	for _, actor := range []string{first, second} {
		reject(t, assign(s, p, "a", actor, true))
	}
	managedClaim(t, s, p, "a", third)
	ok(t, s.SubmitWithIdentity(ctx, p, "a", third, "maker", "maker/fast", headB))
	ok(t, s.Review(ctx, p, "a", "critic", "other", headB, false, "changes"))
	reject(t, s.Recover(ctx, p, "a", lastFor(t, s, p, "a").ID, "park", "too late", ""))
	ok(t, s.SubmitWithIdentity(ctx, p, "a", third, "maker", "maker/fast", headC))
}

func TestRecoveryMigrationAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	id := managedClaim(t, s, p, "a", first)
	before := board(t, s)
	h := history(t, s, p)
	ok(t, s.Close())
	raw := recoveryDB(t, path)
	_, err := raw.Exec(`DROP TRIGGER recovery_assign; DROP TRIGGER recovery_replace;
		DROP TRIGGER recovery_step; DROP TRIGGER recovery_actor;
		DROP VIEW recovery_bindings; DROP TABLE recoveries;`)
	ok(t, err)
	r, err := ledger.OpenExistingReader(path)
	ok(t, err)
	defer r.Close()
	legacy, err := json.Marshal(board(t, r))
	ok(t, err)
	var n int
	ok(t, raw.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='recoveries'`).Scan(&n))
	if n != 0 || strings.Contains(string(legacy), `"recovery"`) || !reflect.DeepEqual(board(t, r), before) {
		t.Fatal("observer migrated or changed legacy board")
	}
	s = store(t, path)
	current, err := json.Marshal(board(t, s))
	ok(t, err)
	if string(current) != string(legacy) {
		t.Fatal("board JSON changed on migration")
	}
	_, err = raw.Exec(`CREATE TRIGGER fail_audit BEFORE INSERT ON events WHEN NEW.action='parked'
		BEGIN SELECT RAISE(ABORT, 'forced failure'); END`)
	ok(t, err)
	if err := s.Recover(ctx, p, "a", id, "park", "pause", ""); err == nil || !strings.Contains(err.Error(), "forced failure") {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(board(t, r), before) || !reflect.DeepEqual(history(t, r, p), h) {
		t.Fatal("partial recovery despite audit failure")
	}
	_, err = raw.Exec(`DROP TRIGGER fail_audit`)
	ok(t, err)
	ok(t, s.Recover(ctx, p, "a", id, "park", "pause", ""))
	if step(t, r, p, "a").State != "parked" {
		t.Fatal("already open reader missed migration")
	}
}

func TestRecoveryEligibility(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	claim(t, s, p, "a", first)
	ok(t, s.RequireAssignments(ctx))
	reject(t, s.Recover(ctx, p, "a", lastFor(t, s, p, "a").ID, "park", "legacy", ""))
	s = fresh(t)
	p = plan(t, s, integrated)
	id := managedClaim(t, s, p, "a", first)
	reject(t, s.Recover(ctx, p, "a", id, "release", "integrated", ""))
	for name, change := range map[string]string{
		"actor":      `UPDATE events SET actor='another' WHERE action='claimed'`,
		"provider":   `UPDATE steps SET provider='other'`,
		"binding":    `UPDATE steps SET coder='another'`,
		"event":      `UPDATE events SET action='assigned' WHERE action='claimed'`,
		"approval":   `UPDATE plans SET state='completed'`,
		"manual":     `UPDATE steps SET kind='manual'`,
		"sha":        `UPDATE steps SET sha='submitted'`,
		"pr":         `UPDATE steps SET pr='published'`,
		"submission": `UPDATE events SET action='submitted' WHERE action='assigned'`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "work.sqlite")
			s := store(t, path)
			p := plan(t, s, basic)
			id := managedClaim(t, s, p, "a", first)
			_, err := recoveryDB(t, path).Exec(change)
			ok(t, err)
			before := board(t, s)
			reject(t, s.Recover(ctx, p, "a", id, "safety-hold", "reason", ""))
			if !reflect.DeepEqual(board(t, s), before) || lastFor(t, s, p, "a").ID != id {
				t.Fatal("changed ineligible work")
			}
		})
	}
}

func TestRecoverySubmitRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s, other := store(t, path), store(t, path)
	p := plan(t, s, basic)
	id := managedClaim(t, s, p, "a", first)
	start := make(chan struct{})
	park, submit := make(chan error, 1), make(chan error, 1)
	go func() {
		<-start
		park <- s.Recover(ctx, p, "a", id, "park", "pause", "")
	}()
	go func() {
		<-start
		submit <- other.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA)
	}()
	close(start)
	pauseErr, submitErr := <-park, <-submit
	if (pauseErr == nil) == (submitErr == nil) {
		t.Fatalf("expected one winner: park=%v submit=%v", pauseErr, submitErr)
	}
	for _, err := range []error{pauseErr, submitErr} {
		if err != nil && strings.Contains(err.Error(), "locked") {
			t.Fatal(err)
		}
	}
	st := step(t, s, p, "a")
	h := history(t, s, p)
	if len(h) != 6 {
		t.Fatal(h)
	}
	if pauseErr == nil {
		if st.State != "parked" || st.SHA != nil || st.Assignment != nil || h[5].Action != "parked" {
			t.Fatal(st, h)
		}
	} else if st.State != "review" || st.Recovery != nil || *st.SHA != headA || st.Assignment == nil || h[5].Action != "submitted" {
		t.Fatal(st, h)
	}
}

func TestRecoverySafetyHoldAndLegacyWriters(t *testing.T) {
	for _, action := range []string{"park", "safety-hold", "release", "reassign"} {
		t.Run(action, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "work.sqlite")
			s := store(t, path)
			p := plan(t, s, basic)
			id := managedClaim(t, s, p, "a", first)
			target := ""
			if action == "reassign" {
				target = second
			}
			ok(t, s.Recover(ctx, p, "a", id, action, "reason", target))
			raw := recoveryDB(t, path)
			var cleared bool
			ok(t, raw.QueryRow(`SELECT state='queued' AND coder IS NULL AND provider IS NULL AND selection IS NULL
				FROM steps LEFT JOIN assignments USING(plan,key) WHERE plan=? AND key='a'`, p).Scan(&cleared))
			if !cleared {
				t.Fatal("raw binding retained")
			}
			blocked := func(query string, args ...any) {
				t.Helper()
				if _, err := raw.Exec(query, args...); err == nil || !strings.Contains(err.Error(), "blocked by operator recovery") {
					t.Fatalf("expected recovery guard: %s: %v", query, err)
				}
			}
			selection := func(actor string) string {
				data, err := json.Marshal(ledger.Assignment{Actor: actor, Provider: "maker", Model: "maker/fast"})
				ok(t, err)
				return string(data)
			}
			const insert = `INSERT INTO assignments VALUES(?,'a',?)`
			const claim = `UPDATE steps SET state='coding',coder=?,provider='maker' WHERE plan=? AND key='a'`
			blocked(insert, p, selection(first))
			blocked(claim, second, p)
			blocked(`UPDATE steps SET state='review',sha=? WHERE plan=? AND key='a'`, headA, p)
			if action == "park" || action == "safety-hold" {
				blocked(insert, p, selection(second))
				reject(t, assign(s, p, "a", second, true))
				_, err := s.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
				reject(t, err)
				reject(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
				if action == "safety-hold" {
					e := lastFor(t, s, p, "a")
					if e.Action != "safety-held" {
						t.Fatal(e)
					}
					reject(t, s.Recover(ctx, p, "a", e.ID, "release", "retry", ""))
					reject(t, s.Recover(ctx, p, "a", e.ID, "reassign", "retry", second))
					reject(t, s.Recover(ctx, p, "a", e.ID, "park", "downgrade", ""))
				}
				if step(t, s, p, "a").State != "parked" {
					t.Fatal("hold lost")
				}
				return
			}
			if action == "reassign" {
				blocked(insert, p, selection(third))
			}
			ok(t, assign(s, p, "a", second, false))
			blocked(`UPDATE assignments SET selection=? WHERE plan=? AND key='a'`, selection(first), p)
			blocked(claim, first, p)
			managedClaim(t, s, p, "a", second)
			blocked(`INSERT INTO events(stamp,plan,step,action,actor,evidence) VALUES('now',?,'a','submitted',?,?)`, p, first, headA)
			ok(t, s.SubmitWithIdentity(ctx, p, "a", second, "maker", "maker/fast", headB))
		})
	}
}
