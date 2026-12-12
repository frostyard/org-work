package ledger_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func scope(t *testing.T, s *ledger.Store, p int64, key string) ledger.StepContext {
	t.Helper()
	c, err := s.StepContext(ctx, p, key)
	ok(t, err)
	b := board(t, s)
	if !reflect.DeepEqual(c.Step, step(t, s, p, key)) || !reflect.DeepEqual(c.Plan, b.Plans[p-1]) || c.Limits != b.Limits {
		t.Fatalf("context disagrees with board: %+v vs %+v", c, b)
	}
	return c
}

func TestReviewBlockPauseAndResume(t *testing.T) {
	path := filepath.Join(t.TempDir(), "attempts.sqlite")
	s := store(t, path)
	ok(t, s.SetLimits(ctx, 3, 2, 3))
	p := plan(t, s, basic)
	managedClaim(t, s, p, "a", first)
	ok(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
	id := lastFor(t, s, p, "a").ID
	ok(t, assign(s, p, "b", second, false)) // unrelated watermark
	before := board(t, s)
	c := scope(t, s, p, "a")
	if c.Attempt == nil || *c.Attempt != id || c.LatestAction != "submitted" || c.LatestActor != first {
		t.Fatal(c)
	}
	block := func(at int64, actor, provider, reason string) error {
		return s.ReviewBlocked(ctx, p, "a", actor, provider, headA, at, reason, "scan", "unit tests", "scanner installed")
	}
	verdict := func(at int64, pass bool) error {
		return s.ReviewAt(ctx, p, "a", "critic", "other", headA, at, pass, "tests verified")
	}
	reject(t, block(id, strings.ToUpper(first), "other", "denied"))
	reject(t, block(id, "critic", "MAKER", "denied"))
	reject(t, block(id, "critic", "other", " "))
	reject(t, block(id+1, "critic", "other", "denied"))
	reject(t, block(0, "critic", "other", "denied"))
	reject(t, verdict(id+1, true))
	reject(t, verdict(0, false))
	ok(t, block(id, "critic", "other", "denied"))
	e := lastFor(t, s, p, "a")
	var evidence ledger.ReviewBlock
	ok(t, json.Unmarshal([]byte(e.Evidence), &evidence))
	want := ledger.ReviewBlock{Provider: "other", SHA: headA, Attempt: id, Reason: "denied", Missing: "scan", Completed: "unit tests", Requires: "scanner installed"}
	if e.Action != "review-blocked" || e.Actor != "critic" || evidence != want || !reflect.DeepEqual(board(t, s), before) {
		t.Fatal(e, board(t, s))
	}
	ok(t, s.Close())
	s = store(t, path)
	ok(t, block(id, "critic", "other", "denied")) // lost reply
	reject(t, block(id, "another", "other", "denied"))
	reject(t, block(id, "critic", "changed", "denied"))
	reject(t, block(id, "critic", "other", "different"))
	reject(t, block(e.ID, "critic", "other", "denied"))
	reject(t, verdict(id, true))
	reject(t, verdict(e.ID, false))
	reject(t, s.Review(ctx, p, "a", "critic", "other", headA, true, "late"))
	reject(t, s.Observe(ctx, p, "a", "pr", headA, pr, "operator", nil))
	old := recoveryDB(t, path)
	legacy := func() {
		t.Helper()
		for _, state := range []string{"coding", "reviewed"} {
			_, err := old.Exec(`UPDATE steps SET state=? WHERE key='a'`, state)
			if err == nil || !strings.Contains(err.Error(), "attempt-aware") {
				t.Fatal("old review writer escaped", err)
			}
		}
	}
	legacy()
	c = scope(t, s, p, "a")
	if c.Attempt != nil || c.LatestEvent != e.ID || c.LatestActor != "critic" || c.ReviewBlocked == nil || *c.ReviewBlocked != want || c.Capacity.Active != 1 {
		t.Fatal(c)
	}
	reject(t, s.Pause(ctx, p, "a", id, "review", headA, "stale"))
	ok(t, s.Pause(ctx, p, "a", e.ID, "review", headA, "wait"))
	c = scope(t, s, p, "a")
	if c.Attempt != nil || c.Capacity.Active != 0 || c.Capacity.Branches != 1 {
		t.Fatal(c)
	}
	reject(t, block(id, "critic", "other", "denied"))
	ok(t, s.Unpause(ctx, p, "a", c.LatestEvent, "scanner restored"))
	c = scope(t, s, p, "a")
	if c.Attempt == nil || *c.Attempt != c.LatestEvent || c.LatestAction != "unpaused" || c.ReviewBlocked != nil {
		t.Fatal(c)
	}
	legacy()
	reject(t, block(id, "critic", "other", "denied"))
	reject(t, verdict(id, true))
	reject(t, s.Review(ctx, p, "a", "critic", "other", headA, true, "late"))
	ok(t, verdict(*c.Attempt, true))
	last := lastFor(t, s, p, "a")
	ok(t, verdict(*c.Attempt, true))
	reject(t, verdict(id, true))
	reject(t, verdict(*c.Attempt, false))
	reject(t, block(*c.Attempt, "critic", "other", "denied"))
	if last.Action != "reviewed" || lastFor(t, s, p, "a").ID != last.ID || last.Evidence != `["other","`+headA+`","tests verified"]` {
		t.Fatal(last)
	}
	ok(t, s.Pause(ctx, p, "a", last.ID, "reviewed", headA, "verify history"))
}

func TestReviewBlockedSupersessionAndRaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "race.sqlite")
	s, other := store(t, path), store(t, path)
	p := plan(t, s, basic)
	claim(t, s, p, "a", first)
	ok(t, s.Submit(ctx, p, "a", first, headA))
	id := lastFor(t, s, p, "a").ID
	block := func(sha string, attempt int64) error {
		return s.ReviewBlocked(ctx, p, "a", "critic", "other", sha, attempt, "denied", "test", "none", "approval")
	}
	reject(t, block(headB, id))
	ok(t, block(headA, id))
	ok(t, s.Submit(ctx, p, "a", first, headA))
	if scope(t, s, p, "a").Attempt != nil {
		t.Fatal("same head reopened block")
	}
	ok(t, s.Submit(ctx, p, "a", first, headB))
	fresh := lastFor(t, s, p, "a").ID
	reject(t, block(headA, id))
	reject(t, block(headB, id))
	reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, fresh, true, "stale"))
	before := len(history(t, s, p))
	result := make(chan error, 1)
	go func() { result <- other.ReviewAt(ctx, p, "a", "critic", "other", headB, fresh, false, "fix") }()
	a, b := block(headB, fresh), <-result
	if (a == nil) == (b == nil) || len(history(t, s, p)) != before+1 {
		t.Fatal("expected exactly one receipt", a, b)
	}
	if b == nil {
		ok(t, s.ReviewAt(ctx, p, "a", "critic", "other", headB, fresh, false, "fix"))
	}
	ok(t, s.Submit(ctx, p, "a", first, headC))
	ok(t, s.Review(ctx, p, "a", "critic", "other", headC, true, "legacy"))
}

func TestReviewAuthorizationAndAtomicity(t *testing.T) {
	for name, query := range map[string]string{
		"pin":                             `UPDATE plans SET revision='wrong'`,
		"invalid pin with matching event": `UPDATE plans SET revision='main'; UPDATE events SET evidence='main' WHERE action='approved'`,
		"approval":                        `UPDATE events SET actor='other' WHERE action='approved'`,
		"late approval": `INSERT INTO events(stamp,plan,action,actor,evidence)
			SELECT stamp,plan,action,actor,evidence FROM events WHERE action='approved'`,
		"claim":         `UPDATE events SET evidence='wrong' WHERE action='claimed'`,
		"missing claim": `DELETE FROM events WHERE action='claimed'`,
		"claim actor":   `UPDATE events SET actor='wrong' WHERE action='claimed'`,
		"submission":    `UPDATE events SET actor='wrong' WHERE action='submitted'`,
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "auth.sqlite")
			s := store(t, path)
			p := plan(t, s, basic)
			claim(t, s, p, "a", first)
			ok(t, s.Submit(ctx, p, "a", first, headA))
			id := lastFor(t, s, p, "a").ID
			raw := recoveryDB(t, path)
			_, err := raw.Exec(query)
			ok(t, err)
			if c, err := s.StepContext(ctx, p, "a"); err == nil && (c.Attempt != nil || c.Approved) {
				t.Fatal("dispatch advertised an unauthorized opening", c)
			}
			reject(t, s.ReviewBlocked(ctx, p, "a", "critic", "other", headA, id, "denied", "scan", "none", "permission"))
			reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, id, true, "verified"))
			if lastFor(t, s, p, "a").ID != id {
				t.Fatal("stale review recorded")
			}
		})
	}
	path := filepath.Join(t.TempDir(), "rollback.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	claim(t, s, p, "a", first)
	ok(t, s.Submit(ctx, p, "a", first, headA))
	id := lastFor(t, s, p, "a").ID
	raw := recoveryDB(t, path)
	_, err := raw.Exec(`CREATE TRIGGER fail_verdict BEFORE UPDATE ON steps BEGIN SELECT RAISE(ABORT,'test'); END`)
	ok(t, err)
	reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, id, true, "verified"))
	if lastFor(t, s, p, "a").ID != id || step(t, s, p, "a").State != "review" {
		t.Fatal("verdict survived aborted transition")
	}
}

func TestReviewBlockInputAndEvidence(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	claim(t, s, p, "a", first)
	ok(t, s.Submit(ctx, p, "a", first, headA))
	id := lastFor(t, s, p, "a").ID
	block := func(args [6]string) error {
		return s.ReviewBlocked(ctx, p, "a", args[0], args[1], headA, id, args[2], args[3], args[4], args[5])
	}
	text := strings.Repeat("é", 2048)
	args := [6]string{"critic", "other", text, "\tscan\n", "tests: <ok> & \"passed\"", "install scanner"}
	for i := range args {
		tooLong := text + "!"
		if i < 2 {
			tooLong = strings.Repeat("x", 257)
		}
		for _, value := range []string{"", " \t\n", "x\x00y", "bad\xff", tooLong} {
			bad := args
			bad[i] = value
			reject(t, block(bad))
		}
	}
	for _, fields := range [][3]string{{"critic", " Maker ", "ok"}, {" " + strings.ToUpper(first), "other", "ok"},
		{"critic\xff", "other", "ok"}, {"critic", "other\xff", "ok"}, {"critic", "other", "ok\xff"}} {
		reject(t, s.ReviewAt(ctx, p, "a", fields[0], fields[1], headA, id, true, fields[2]))
	}
	if lastFor(t, s, p, "a").ID != id {
		t.Fatal("invalid input wrote a receipt")
	}
	ok(t, block(args))
	want := ledger.ReviewBlock{Provider: args[1], SHA: headA, Attempt: id, Reason: text, Missing: args[3], Completed: args[4], Requires: args[5]}
	if c := scope(t, s, p, "a"); c.ReviewBlocked == nil || *c.ReviewBlocked != want {
		t.Fatal("evidence changed")
	}
}

func TestReviewBlockMalformedReceipt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "block.sqlite")
	s := store(t, path)
	p := plan(t, s, basic)
	managedClaim(t, s, p, "a", first)
	ok(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
	id := lastFor(t, s, p, "a").ID
	ok(t, s.ReviewBlocked(ctx, p, "a", "critic", "other", headA, id, "denied", "scan", "none", "permission"))
	e := lastFor(t, s, p, "a")
	raw := recoveryDB(t, path)
	for _, evidence := range []string{
		`{"provider":"maker",` + e.Evidence[1:], `{"Provider":"maker",` + e.Evidence[1:],
		`{"passed":true,` + e.Evidence[1:], strings.Replace(e.Evidence, "other", " MAKER ", 1),
		strings.Replace(e.Evidence, "scan", strings.Repeat("x", 4097), 1),
	} {
		_, err := raw.Exec(`UPDATE events SET evidence=? WHERE id=?`, evidence, e.ID)
		ok(t, err)
		_, err = s.StepContext(ctx, p, "a")
		reject(t, err)
		reject(t, s.Pause(ctx, p, "a", e.ID, "review", headA, "wait"))
	}
}

func TestReviewManagedReceiptIntegrity(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		resume      bool
	}{
		{"model", `UPDATE assignments SET selection=json_set(selection,'$.model','maker/slow')`, false},
		{"missing selection", `DELETE FROM assignments`, false},
		{"wrong selector", `UPDATE events SET actor='other' WHERE action='assigned'`, false},
		{"stale watermark", `UPDATE events SET evidence=json_set(evidence,'$.event',1) WHERE action='unpaused'`, true},
		{"missing pause", `DELETE FROM events WHERE action='paused'`, true},
		{"wrong submitter", `UPDATE events SET actor='other' WHERE action='submitted'`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "chain.sqlite")
			s := store(t, path)
			p := plan(t, s, basic)
			managedClaim(t, s, p, "a", first)
			ok(t, s.SubmitWithIdentity(ctx, p, "a", first, "maker", "maker/fast", headA))
			if tc.resume {
				ok(t, s.Pause(ctx, p, "a", lastFor(t, s, p, "a").ID, "review", headA, "wait"))
				ok(t, s.Unpause(ctx, p, "a", lastFor(t, s, p, "a").ID, "review"))
			}
			id := lastFor(t, s, p, "a").ID
			_, err := recoveryDB(t, path).Exec(tc.query)
			ok(t, err)
			_, err = s.StepContext(ctx, p, "a")
			reject(t, err)
			reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, id, true, "checked"))
			reject(t, s.ReviewBlocked(ctx, p, "a", "critic", "other", headA, id, "denied", "scan", "none", "permission"))
			if lastFor(t, s, p, "a").ID != id {
				t.Fatal("invalid chain accepted")
			}
		})
	}
}

func TestReviewHeadReuseAndLegacyClaim(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	claim(t, s, p, "a", first)
	ok(t, s.RequireAssignments(ctx)) // existing unmanaged claims remain valid
	submit := func(sha string) int64 {
		t.Helper()
		ok(t, s.Submit(ctx, p, "a", first, sha))
		return lastFor(t, s, p, "a").ID
	}
	firstA := submit(headA)
	ok(t, s.ReviewBlocked(ctx, p, "a", "critic", "other", headA, firstA, "denied", "scan", "none", "permission"))
	blocked := lastFor(t, s, p, "a")
	before := history(t, s, p)
	b := submit(headB)
	legacy := func(sha string) error { return s.Review(ctx, p, "a", "critic", "other", sha, true, "ok") }
	ok(t, legacy(headB))
	reject(t, legacy(headB))
	secondA := submit(headA)
	reject(t, legacy(headA))
	for _, id := range []int64{firstA, blocked.ID, b} {
		reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, id, true, "ok"))
		reject(t, s.ReviewBlocked(ctx, p, "a", "critic", "other", headA, id, "denied", "scan", "none", "permission"))
	}
	ok(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, secondA, true, "ok"))
	last := lastFor(t, s, p, "a")
	reject(t, legacy(headA))
	reject(t, s.ReviewAt(ctx, p, "a", "critic", "changed", headA, secondA, true, "ok"))
	reject(t, s.ReviewAt(ctx, p, "a", "another", "other", headA, secondA, true, "ok"))
	reject(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, last.ID, true, "ok"))
	ok(t, s.ReviewAt(ctx, p, "a", "critic", "other", headA, secondA, true, "ok"))
	if lastFor(t, s, p, "a").ID != last.ID || !reflect.DeepEqual(history(t, s, p)[:len(before)], before) {
		t.Fatal("late review changed evidence")
	}
}

func TestStepContextGlobalGates(t *testing.T) {
	s := fresh(t)
	p := plan(t, s, basic)
	q := plan(t, s, strings.ReplaceAll(basic, "Example/Lib", "Example/Other"))
	managedCI(t, s, p, first, headA, pr)
	ok(t, s.Observe(ctx, p, "a", "green", headA, "checks", "operator", nil))
	claim(t, s, q, "a", second)
	ok(t, s.SetLimits(ctx, 1, 1, 1))
	c := scope(t, s, p, "b")
	if c.Capacity != (ledger.Capacity{Active: 1, Branches: 1, Human: 1}) || len(c.Step.Blockers) != 3 ||
		!reflect.DeepEqual(c.Reservations, []ledger.Reservation{{Plan: q, Key: "a", State: "coding", Actor: second}}) {
		t.Fatal(c)
	}
	_, err := s.Claim(ctx, p, "b", third, "maker")
	if err == nil || err.Error() != strings.Join(c.Step.Blockers, "; ") {
		t.Fatal("claim and scoped gate mismatch", c.Step.Blockers, err)
	}
}

func TestStepContextGatesAndReservations(t *testing.T) {
	s := fresh(t)
	ok(t, s.RequireAssignments(ctx))
	p := plan(t, s, basic)
	q := plan(t, s, strings.Replace(basic, `"deps":[]`, `"deps":["b"]`, 1))
	_, err := s.StepContext(ctx, q, "unknown")
	reject(t, err)
	ok(t, assign(s, p, "a", first, false))
	ok(t, assign(s, p, "b", first, false)) // conflicting selections, not active slots
	c := scope(t, s, q, "a")
	if !c.Approved || !c.AssignmentsRequired || c.LatestEvent != 0 || c.Capacity.Active != 0 || len(c.Reservations) != 2 || len(c.Dependencies) != 1 || c.Dependencies[0].Key != "b" {
		t.Fatal(c)
	}
	ok(t, s.QueueHold(ctx, p, "b", lastFor(t, s, p, "b").ID, "hold-assignment", "waiting", "", "", 0, ""))
	scope(t, s, p, "b")
	id := managedCI(t, s, p, first, headA, pr)
	ok(t, s.QueueHold(ctx, p, "a", id, "hold-ci", "red", headA, pr, 0, ""))
	c = scope(t, s, q, "a")
	if len(c.Reservations) != 0 || c.Capacity.Branches != 1 || c.Capacity.Active != 0 || len(c.Step.Blockers) != 2 {
		t.Fatal(c)
	}
	ok(t, s.QueueHold(ctx, p, "a", lastFor(t, s, p, "a").ID, "resume-held", "rework", "", "", 0, ""))
	c = scope(t, s, p, "a")
	if c.Capacity.Active != 1 || len(c.Reservations) != 1 || c.Reservations[0].State != "ci-rework" || c.Reservations[0].Actor != first {
		t.Fatal(c)
	}
	ok(t, s.Pause(ctx, p, "a", c.LatestEvent, "ci-rework", headA, "stopped"))
	if c = scope(t, s, p, "a"); c.Capacity.Active != 0 || len(c.Reservations) != 0 || c.Capacity.Branches != 1 {
		t.Fatal(c)
	}
}
