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

func TestPausePhaseRoundTrips(t *testing.T) {
	path := filepath.Join(t.TempDir(), "work.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	ok(t, assign(s, p, "a", second, false))
	ok(t, assign(s, p, "a", first, true))
	cycle := func(phase, sha string) {
		t.Helper()
		before := step(t, s, p, "a")
		id := lastFor(t, s, p, "a").ID
		reject(t, s.Pause(ctx, p, "a", id-1, phase, sha, "stale"))
		reject(t, s.Pause(ctx, p, "a", id, phase, sha, " \t"))
		reject(t, s.Pause(ctx, p, "a", id, "wrong", sha, "wrong phase"))
		reject(t, s.Pause(ctx, p, "a", id, phase, headC, "wrong head"))
		if sha != "" {
			reject(t, s.Pause(ctx, p, "a", id, phase, "", "missing head"))
		}
		ok(t, s.Pause(ctx, p, "a", id, phase, sha, "stopped"))
		got := step(t, s, p, "a")
		want := ledger.Pause{Phase: phase, Reason: "stopped", Event: id}
		if got.State != "paused" || got.Pause == nil || *got.Pause != want || len(got.Blockers) == 0 {
			t.Fatal(got)
		}
		got.State, got.Pause, got.Blockers = phase, nil, before.Blockers
		if !reflect.DeepEqual(got, before) {
			t.Fatal("binding changed", got, before)
		}
		e := lastFor(t, s, p, "a")
		var evidence struct {
			ledger.Pause
			Assignment ledger.Assignment `json:"assignment"`
			SHA, PR    *string
		}
		ok(t, json.Unmarshal([]byte(e.Evidence), &evidence))
		if e.Actor != "operator" || e.Action != "paused" || evidence.Pause != want || evidence.Assignment != *before.Assignment || !reflect.DeepEqual(evidence.SHA, before.SHA) || !reflect.DeepEqual(evidence.PR, before.PR) {
			t.Fatal(e)
		}
		reject(t, s.Pause(ctx, p, "a", e.ID, "paused", sha, "duplicate"))
		reject(t, s.Recover(ctx, p, "a", e.ID, "release", "race", ""))
		reject(t, s.QueueHold(ctx, p, "a", e.ID, "hold-assignment", "race", "", "", 0, ""))
		reject(t, s.QueueHold(ctx, p, "a", e.ID, "hold-ci", "race", sha, pr, 0, ""))
		reject(t, assign(s, p, "a", second, true))
		_, err := s.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
		reject(t, err)
		reject(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headC))
		reject(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", sha))
		reject(t, s.Review(ctx, p, "a", "critic", "other", sha, true, "race"))
		for _, action := range []string{"pr", "green", "merged"} {
			reject(t, s.Observe(ctx, p, "a", action, sha, pr, "operator", nil))
		}
		reject(t, s.Unpause(ctx, p, "a", id, "stale"))
		reject(t, s.Unpause(ctx, p, "a", e.ID, " "))
		ok(t, s.Unpause(ctx, p, "a", e.ID, "retry"))
		reject(t, s.Unpause(ctx, p, "a", e.ID, "duplicate"))
		if restored := step(t, s, p, "a"); !reflect.DeepEqual(restored, before) {
			t.Fatal(restored, before)
		}
		last := lastFor(t, s, p, "a")
		var decision ledger.Pause
		ok(t, json.Unmarshal([]byte(last.Evidence), &decision))
		if last.ID != e.ID+1 || last.Action != "unpaused" || last.Actor != "operator" || decision.Event != e.ID || decision.Reason != "retry" || decision.Phase != phase {
			t.Fatal(last)
		}
	}
	cycle("queued", "")
	wait := func(action, sha, url string) {
		ok(t, s.QueueHold(ctx, p, "a", lastFor(t, s, p, "a").ID, action, "upstream", sha, url, 0, ""))
	}
	forbidden := func(phase, sha string) {
		t.Helper()
		id := lastFor(t, s, p, "a").ID
		reject(t, s.Pause(ctx, p, "a", id, phase, sha, "stop"))
		reject(t, s.Unpause(ctx, p, "a", id, "resume"))
	}
	wait("hold-assignment", "", "")
	forbidden("assignment-held", "")
	wait("resume-held", "", "")
	cycle("queued", "")
	managedClaim(t, s, p, "a", first)
	cycle("coding", "")
	cycle("coding", "")
	submit := func(sha string) error { return s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", sha) }
	ok(t, submit(headA))
	cycle("review", headA)
	ok(t, s.Review(ctx, p, "a", "critic", "other", headA, false, "needs fix"))
	cycle("coding", headA)
	reject(t, submit(headA))
	ok(t, submit(headB))
	ok(t, s.Review(ctx, p, "a", "critic", "other", headB, true, "good"))
	cycle("reviewed", headB)
	ok(t, s.Observe(ctx, p, "a", "pr", headB, pr, "operator", nil))
	cycle("ci", headB)
	wait("hold-ci", headB, pr)
	forbidden("ci-held", headB)
	wait("resume-held", "", "")
	cycle("ci-rework", headB)
	reject(t, submit(headB))
	ok(t, submit(headA))
	cycle("review", headA) // new head, same PR, no wait left
	ok(t, s.Review(ctx, p, "a", "critic", "other", headA, true, "fresh"))
	ok(t, s.Observe(ctx, p, "a", "pr", headA, pr, "operator", nil))
	cycle("ci", headA)
	ok(t, s.Observe(ctx, p, "a", "green", headA, "ok", "operator", nil))
	forbidden("ready-for-human", headA)
	ok(t, s.Observe(ctx, p, "a", "merged", headA, "confirmed", "operator", nil))
	forbidden("done", headA) // plan is still approved
}

func TestPauseCapacityAndReservations(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, strings.TrimSuffix(basic, "]")+`,{"key":"c","repo":"Example/Lib","brief":"wait","done":"proof","deps":["a"]}]`)
	q := plan(t, s, strings.ReplaceAll(basic, "Example/Lib", "Example/Other"))
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	pause := func(phase, sha string) int64 {
		t.Helper()
		ok(t, s.Pause(ctx, p, "a", lastFor(t, s, p, "a").ID, phase, sha, "stopped"))
		if !slices.Contains(step(t, s, p, "c").Blockers, "Waiting for a") {
			t.Fatal("pause satisfied dependency")
		}
		return lastFor(t, s, p, "a").ID
	}
	ok(t, assign(s, p, "a", first, false))
	id := pause("queued", "")
	resume := func() error { return s.Unpause(ctx, p, "a", id, "retry") }
	ok(t, assign(s, p, "b", first, false))
	reject(t, resume()) // another selection, not yet claimed
	ok(t, s.Pause(ctx, p, "b", lastFor(t, s, p, "b").ID, "queued", "", "stopped too"))
	ok(t, resume()) // a paused selection does not reserve a coder
	managedClaim(t, s, p, "a", first)
	id = pause("coding", "")
	if got := step(t, s, p, "c").Blockers; !slices.Equal(got, []string{"Waiting for a"}) {
		t.Fatal(got)
	}
	ok(t, assign(s, q, "a", first, false))
	reject(t, resume())
	busy := managedClaim(t, s, q, "a", first)
	ok(t, s.SetLimits(ctx, 2, 1, 1))
	reject(t, resume()) // coder claimed elsewhere, spare capacity
	ok(t, s.Recover(ctx, q, "a", busy, "park", "cancelled", ""))
	ok(t, resume())
	ok(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
	id = pause("review", headA)
	if got := step(t, s, p, "c").Blockers; !slices.Equal(got, []string{"Waiting for a", "Repository branch limit"}) {
		t.Fatal(got)
	}
	reject(t, s.Unpause(ctx, p, "b", lastFor(t, s, p, "b").ID, "branch occupied"))
	busy = managedClaim(t, s, q, "b", first)
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	reject(t, resume()) // active limit
	ok(t, s.SetLimits(ctx, 2, 1, 1))
	ok(t, resume()) // reuses branch, review does not reserve busy coder
	ok(t, s.Recover(ctx, q, "b", busy, "park", "cancelled", ""))
	id = pause("review", headA)
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	r := plan(t, s, basic)
	managedCI(t, s, r, second, headB, pr+"3")
	ok(t, s.SetLimits(ctx, 2, 1, 1))
	reject(t, resume()) // lower branch cap than the two existing heads
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	ok(t, s.Observe(ctx, r, "a", "green", headB, "green", "operator", nil))
	reject(t, resume()) // human gate
	ok(t, s.Observe(ctx, r, "a", "merged", headB, "confirmed", "operator", nil))
	ok(t, resume())
}

func TestPauseEligibilityAndRecovery(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	reject(t, s.Pause(ctx, p, "a", 1, "queued", "", "unassigned"))
	claim(t, s, p, "a", first)
	reject(t, s.Pause(ctx, p, "a", lastFor(t, s, p, "a").ID, "coding", "", "legacy"))
	ok(t, s.SetLimits(ctx, 5, 5, 5))
	q := plan(t, s, integrated)
	id := managedClaim(t, s, q, "a", second)
	reject(t, s.Pause(ctx, q, "a", id, "coding", "", "integrated"))
	managedClaim(t, s, p, "b", third)
	cycle := func(phase string) {
		id := lastFor(t, s, p, "b").ID
		ok(t, s.Pause(ctx, p, "b", id, phase, "", "stopped"))
		ok(t, s.Unpause(ctx, p, "b", lastFor(t, s, p, "b").ID, "returned"))
		reject(t, s.Pause(ctx, p, "b", id, phase, "", "stale cycle"))
	}
	cycle("coding")
	ok(t, s.Recover(ctx, p, "b", lastFor(t, s, p, "b").ID, "reassign", "stopped", "implementer-new"))
	ok(t, assign(s, p, "b", "implementer-new", false))
	cycle("queued")
	managedClaim(t, s, p, "b", "implementer-new")
	cycle("coding")
	ok(t, s.Recover(ctx, p, "b", lastFor(t, s, p, "b").ID, "safety-hold", "stop", ""))
	id = lastFor(t, s, p, "b").ID
	reject(t, s.Pause(ctx, p, "b", id, "parked", "", "bypass"))
	reject(t, s.Unpause(ctx, p, "b", id, "bypass"))
}

func TestPauseMigrationReworkFencesAndRollback(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	id := managedCI(t, s, p, first, headA, pr)
	ok(t, s.QueueHold(ctx, p, "a", id, "hold-ci", "red", headA, pr, 0, ""))
	ok(t, s.QueueHold(ctx, p, "a", lastFor(t, s, p, "a").ID, "resume-held", "fix", "", "", 0, ""))
	id = lastFor(t, s, p, "a").ID
	before, events := board(t, s), history(t, s, p)
	ok(t, s.Close())
	raw := recoveryDB(t, path)
	exec := func(query string) {
		t.Helper()
		_, err := raw.Exec(query)
		ok(t, err)
	}
	exec(`DROP TABLE pauses; DROP TRIGGER wait_event; DROP TRIGGER wait_busy;
		CREATE TRIGGER wait_event BEFORE INSERT ON events WHEN NEW.action IN ('paused','unpaused')
		BEGIN SELECT RAISE(ABORT,'legacy wait fence'); END;
		CREATE TRIGGER wait_busy BEFORE UPDATE ON steps WHEN NEW.state='coding'
		BEGIN SELECT RAISE(ABORT,'legacy busy fence'); END`)
	r, err := ledger.OpenExistingReader(path)
	ok(t, err)
	defer r.Close()
	data, err := json.Marshal(board(t, r))
	ok(t, err)
	var n int
	ok(t, raw.QueryRow(`SELECT count(*) FROM sqlite_schema WHERE name='pauses'`).Scan(&n))
	if n != 0 || strings.Contains(string(data), `"pause"`) || !reflect.DeepEqual(board(t, r), before) {
		t.Fatal("legacy reader migrated or changed board")
	}
	s = store(t, path)
	pause := func() error { return s.Pause(ctx, p, "a", id, "ci-rework", headA, "restart") }
	exec(`CREATE TRIGGER fail_pause BEFORE INSERT ON pauses BEGIN SELECT RAISE(ABORT,'test'); END`)
	reject(t, pause())
	if !reflect.DeepEqual(board(t, r), before) || !reflect.DeepEqual(history(t, r, p), events) {
		t.Fatal("partial migration or pause")
	}
	exec(`DROP TRIGGER fail_pause`)
	ok(t, pause())
	ok(t, s.Close())
	s = store(t, path)
	paused := step(t, r, p, "a")
	if paused.State != "paused" || paused.Pause.Phase != "ci-rework" || !reflect.DeepEqual(paused.Hold, before.Steps[0].Hold) {
		t.Fatal(paused)
	}
	for _, query := range []string{
		`UPDATE steps SET state='review', sha='stale' WHERE key='a'`,
		`DELETE FROM steps WHERE key='a'`,
		`INSERT OR REPLACE INTO steps SELECT * FROM steps WHERE key='a'`,
		`UPDATE assignments SET selection='{}' WHERE key='a'`,
		`DELETE FROM assignments WHERE key='a'`,
		`INSERT OR REPLACE INTO assignments VALUES(1,'a','{}')`,
		`UPDATE queue_waits SET phase='ci-held' WHERE key='a'`,
		`DELETE FROM queue_waits WHERE key='a'`,
		`INSERT OR REPLACE INTO queue_waits SELECT * FROM queue_waits`,
		`INSERT INTO recoveries VALUES(1,'a','{}')`,
		`INSERT INTO events(stamp,plan,step,action,actor,evidence) VALUES('now',1,'a','resume-held','operator','stale')`,
	} {
		if _, err := raw.Exec(query); err == nil {
			t.Fatal("stale writer escaped", query)
		}
	}
	id = lastFor(t, r, p, "a").ID
	resume := func() error { return s.Unpause(ctx, p, "a", id, "returned") }
	ok(t, s.SetLimits(ctx, 2, 2, 1))
	ok(t, assign(s, p, "b", first, false))
	reject(t, resume())                       // competing queued reservation
	busy := managedClaim(t, s, p, "b", first) // paused CI rework no longer reserves its coder
	reject(t, resume())
	ok(t, s.Recover(ctx, p, "b", busy, "park", "stop", ""))
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	exec(`CREATE TRIGGER fail_unpause BEFORE INSERT ON events WHEN NEW.action='unpaused' BEGIN SELECT RAISE(ABORT,'test'); END`)
	reject(t, resume())
	if !reflect.DeepEqual(step(t, r, p, "a"), paused) || lastFor(t, r, p, "a").ID != id {
		t.Fatal("partial resume")
	}
	exec(`DROP TRIGGER fail_unpause`)
	ok(t, resume())
	if !reflect.DeepEqual(step(t, r, p, "a"), before.Steps[0]) {
		t.Fatal("original wait binding lost")
	}
	other := plan(t, s, basic)
	_, err = raw.Exec(`UPDATE steps SET state='coding',coder='implementer-one',provider='maker' WHERE key='b' AND plan=?`, other)
	if err == nil || !strings.Contains(err.Error(), "busy with CI rework") {
		t.Fatal("restored rework must fence stale claims", err)
	}
	ok(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headB))
}

func TestPauseStaleBindingsAndApproval(t *testing.T) {
	for name, query := range map[string]string{
		"approval":       `UPDATE plans SET state='accepted'`,
		"pin":            `UPDATE plans SET revision='wrong'`,
		"assignment":     `UPDATE assignments SET selection=json_set(selection,'$.model','maker/wrong')`,
		"claim":          `UPDATE events SET actor='stale' WHERE action='claimed'`,
		"coder":          `UPDATE steps SET coder='stale' WHERE key='a'`,
		"provider":       `UPDATE steps SET provider='stale' WHERE key='a'`,
		"submission":     `UPDATE events SET evidence='wrong' WHERE action='submitted'`,
		"review":         `UPDATE events SET evidence='[]' WHERE action='reviewed'`,
		"PR":             `UPDATE steps SET pr=pr||'3' WHERE key='a'`,
		"receipt":        `UPDATE events SET evidence='[]' WHERE action='pr'`,
		"pause decision": `UPDATE events SET evidence='{}' WHERE action='paused'`,
		"pause snapshot": `UPDATE pauses SET snapshot=json_set(snapshot,'$.reason','edited')`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "stale.sqlite")
			s := store(t, path)
			p := plan(t, s, basic)
			id := managedCI(t, s, p, first, headA, pr)
			raw := recoveryDB(t, path)
			pause := func() error { return s.Pause(ctx, p, "a", id, "ci", headA, "stop") }
			if !strings.HasPrefix(name, "pause") {
				_, err := raw.Exec(query)
				ok(t, err)
				reject(t, pause())
				if lastFor(t, s, p, "a").ID != id {
					t.Fatal("pause audited despite stale receipt")
				}
				path = filepath.Join(t.TempDir(), "resume.sqlite")
				s = store(t, path)
				p = plan(t, s, basic)
				id = managedCI(t, s, p, first, headA, pr)
				raw = recoveryDB(t, path)
			}
			ok(t, pause())
			id = lastFor(t, s, p, "a").ID
			if _, err := raw.Exec(query); err != nil {
				if !strings.Contains(err.Error(), "operator pause") {
					t.Fatal(err)
				}
			} else {
				reject(t, s.Unpause(ctx, p, "a", id, "stale"))
			}
			if lastFor(t, s, p, "a").ID != id {
				t.Fatal("unpause audited despite stale binding")
			}
		})
	}
}

func TestPauseRaces(t *testing.T) {
	for _, phase := range []string{"queued", "coding", "ci", "unpause"} {
		t.Run(phase, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "race.sqlite")
			s, other := store(t, path), store(t, path)
			p := plan(t, s, basic)
			ok(t, s.SetLimits(ctx, 1, 1, 1))
			var sha string
			var compete func() error
			switch phase {
			case "queued":
				ok(t, assign(s, p, "a", first, false))
				compete = func() error {
					_, err := other.ClaimWithModel(ctx, p, "a", first, "maker", "maker/fast")
					return err
				}
			case "coding":
				managedClaim(t, s, p, "a", first)
				compete = func() error { return other.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA) }
			case "ci":
				managedCI(t, s, p, first, headA, pr)
				sha = headA
				compete = func() error { return other.Observe(ctx, p, "a", "green", headA, "ok", "operator", nil) }
			case "unpause":
				id := managedClaim(t, s, p, "a", first)
				ok(t, s.Pause(ctx, p, "a", id, "coding", "", "stopped"))
				ok(t, assign(s, p, "b", second, false))
				compete = func() error {
					_, err := other.ClaimWithModel(ctx, p, "b", second, "maker", "maker/fast")
					return err
				}
			}
			id, count := lastFor(t, s, p, "a").ID, len(history(t, s, p))
			start, result := make(chan struct{}), make(chan error, 1)
			go func() { <-start; result <- compete() }()
			close(start)
			var err error
			if phase == "unpause" {
				err = s.Unpause(ctx, p, "a", id, "retry")
			} else {
				err = s.Pause(ctx, p, "a", id, phase, sha, "stop")
			}
			race := <-result
			if (err == nil) == (race == nil) || len(history(t, s, p)) != count+1 {
				t.Fatal("expected one winner", err, race, board(t, s))
			}
			for _, failure := range []error{err, race} {
				if failure != nil && strings.Contains(failure.Error(), "locked") {
					t.Fatal(failure)
				}
			}
		})
	}
}
