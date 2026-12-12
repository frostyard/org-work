package dashboard

import (
	"bytes"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func TestQueueWaitsAreNotInterventions(t *testing.T) {
	required := true
	worker := "implementer-river"
	assignment := &ledger.Assignment{Actor: worker}
	steps := []ledger.Step{
		{Key: "busy", Kind: "code", State: "coding", Coder: &worker},
		{Key: "unassigned", Kind: "code", State: "queued"},
		{Key: "selected", Kind: "code", State: "queued", Assignment: assignment},
		{Key: "limited", Kind: "code", State: "queued", Blockers: []string{"Human review queue full", "Active work limit", "Repository branch limit"}},
		{Key: "dependent", Kind: "code", State: "queued", Deps: []string{"busy"}, Blockers: []string{"Waiting for busy"}},
		{Key: "missing", Kind: "code", State: "queued", Deps: []string{"absent"}, Blockers: []string{"Waiting for absent"}},
		{Key: "unexpected", Kind: "code", State: "queued", Blockers: []string{"Waiting for operator intervention"}},
		{Key: "verify", Kind: "manual", State: "queued"},
	}
	for i := range steps {
		steps[i].Plan = 1
	}
	v := project(ledger.DashboardSnapshot{
		Board:               ledger.Board{Plans: []ledger.Plan{{ID: 1, State: "approved"}}, Steps: steps},
		AssignmentsRequired: &required,
	})
	if v.Queued != 4 || v.Blocked != 2 || v.Active != 1 || v.Human != 1 {
		t.Fatalf("wrong summary: %+v", v)
	}
	for i, want := range []string{"In progress", "Queued · Waiting for worker", "Queued · Waiting for worker", "Queued · Waiting for capacity", "Queued · Waiting for prerequisites", "Missing prerequisite", "Blocked", "Needs verification"} {
		if got := v.Plans[0].Steps[i].Status.Label; got != want {
			t.Errorf("%s: badge = %q, want %q", steps[i].Key, got, want)
		}
	}
	var out bytes.Buffer
	if err := pages.ExecuteTemplate(&out, "work", v); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	requireText(t, html, "Queued steps</dt><dd>4", "Blocked steps</dt><dd>2", "Selected worker is coding another step", "Human review queue full", "Active work limit", "Repository branch limit", "Waiting for operator intervention")
	if strings.Count(html, "Waiting for orchestrator selection") != 1 || strings.Count(html, "Other blockers") != 1 {
		t.Fatal("ordinary waits mislabeled as blockers or ineligible work shown awaiting selection")
	}
}

func TestPauseProjection(t *testing.T) {
	worker, sha, pr := "implementer-river", strings.Repeat("a", 40), "https://github.com/acme/lib/pull/42"
	assignment := &ledger.Assignment{Actor: worker, Model: "demo/model"}
	for _, phase := range []string{"queued", "coding", "ci"} {
		t.Run(phase, func(t *testing.T) {
			pause := &ledger.Pause{Phase: phase, Event: 17, Reason: "Operator <note>"}
			st := ledger.Step{Plan: 1, Key: "build", Kind: "code", State: "paused", Assignment: assignment, Pause: pause, Blockers: []string{"Paused by operator: " + pause.Reason}}
			if phase != "queued" {
				st.Coder = &worker
			}
			if phase == "ci" {
				st.SHA, st.PR = &sha, &pr
			}
			queued := ledger.Step{Plan: 1, Key: "other", Kind: "code", State: "queued", Assignment: assignment}
			v := project(ledger.DashboardSnapshot{
				Board:    ledger.Board{Plans: []ledger.Plan{{ID: 1, State: "approved"}}, Steps: []ledger.Step{st, queued}},
				Activity: []ledger.Event{{Action: "paused", Evidence: `{"phase":"coding","reason":"worker unavailable","event":17}`}, {Action: "unpaused"}},
			})
			if v.Blocked != 1 || v.Queued != 1 || v.Active != 0 || v.Plans[0].Steps[0].Status.Label != "Paused" || v.Plans[0].Steps[1].Status.Label != "Queued" {
				t.Fatalf("paused step counted as active or reserved a worker: %+v", v)
			}
			var out bytes.Buffer
			if err := pages.ExecuteTemplate(&out, "work", v); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			requireText(t, html, "Step paused", "Phase: coding", "worker unavailable", "Step unpaused", "No worker reserved", "No active work slot used", phase+" · Prior event 17", "Pause reason</dt><dd>Operator &lt;note&gt;", worker, assignment.Model)
			if strings.Count(html, "Operator &lt;note&gt;") != 1 || strings.Contains(html, "<note>") || strings.Contains(html, "Unknown · not recorded") {
				t.Fatal("pause reason duplicated or unsafe, or binding lost")
			}
			if phase == "ci" {
				requireText(t, html, "Repository branch retained", sha, `href="`+pr+`"`)
			} else if strings.Contains(html, "Repository branch retained") {
				t.Fatal("unsubmitted pause shown occupying branch capacity")
			}
		})
	}
}
