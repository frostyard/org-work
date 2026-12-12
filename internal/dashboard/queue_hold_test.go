package dashboard

import (
	"bytes"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func TestQueueHoldProjection(t *testing.T) {
	worker, sha, pr := "implementer-old", strings.Repeat("a", 40), "https://github.com/acme/lib/pull/42"
	assignment := &ledger.Assignment{Actor: worker, Model: "demo/old", Reason: "original selection"}
	for _, tc := range []struct {
		state, badge, action, event string
	}{
		{"assignment-held", "Assignment held", "hold-assignment", "Assignment suspended"},
		{"ci-held", "CI held", "hold-ci", "CI hold applied"},
		{"ci-rework", "CI rework · Awaiting new submission", "resume-held", "Held step resumed"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			st := ledger.Step{Plan: 1, Key: "build", Kind: "code", State: tc.state, Assignment: assignment, Hold: &ledger.Hold{Reason: "Operator <note>"}}
			if st.State != "ci-rework" {
				st.Blockers = []string{"Held by operator: " + st.Hold.Reason}
			}
			if st.State != "assignment-held" {
				st.Coder, st.SHA, st.PR = &worker, &sha, &pr
				st.Hold.FixPlan, st.Hold.FixKey = 2, "fix"
			}
			queued := ledger.Step{Plan: 1, Key: "other", Kind: "code", State: "queued", Assignment: assignment}
			v := project(ledger.DashboardSnapshot{
				Board:    ledger.Board{Plans: []ledger.Plan{{ID: 1, State: "approved"}}, Steps: []ledger.Step{st, queued}},
				Activity: []ledger.Event{{Plan: 1, Step: &st.Key, Actor: "operator", Action: tc.action}},
			})
			steps := v.Plans[0].Steps
			if steps[0].Status.Label != tc.badge || v.Queued != 1 || v.Complete != 0 {
				t.Fatalf("wrong status or capacity: %+v", v)
			}
			var out bytes.Buffer
			if err := pages.ExecuteTemplate(&out, "work", v); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			requireText(t, html, tc.event, "Hold reason</dt><dd>Operator &lt;note&gt;")
			if strings.Count(html, "Operator &lt;note&gt;") != 1 || strings.Contains(html, "<note>") {
				t.Fatal("hold reason duplicated or not escaped")
			}
			if st.State == "ci-rework" {
				if v.Active != 1 || v.Blocked != 0 || steps[1].Status.Label != "Queued · Waiting for worker" {
					t.Fatalf("rework must occupy worker and active slot: %+v", v)
				}
			} else {
				if v.Active != 0 || v.Blocked != 1 || steps[1].Status.Label != "Queued" {
					t.Fatalf("hold reserved a worker or active slot: %+v", v)
				}
				requireText(t, html, "Previous assignment</dt><dd>implementer-old", "original selection")
			}
			if st.State == "assignment-held" {
				requireText(t, html, "No worker reserved", "Not claimed yet")
			} else {
				requireText(t, html, `href="#`+stepID(2, "fix")+`">Plan 2 / fix`, `href="`+pr+`"`, sha)
			}
		})
	}
}

func TestQueueHoldActivity(t *testing.T) {
	e := ledger.Event{Action: "hold-ci", Evidence: `{"assignment":{"actor":"worker","model":"demo/model"},"reason":"red on base","fix_plan":2,"fix_key":"fix","sha":"abc","pr":"https://github.com/acme/lib/pull/42"}`}
	got := strings.Join(describe(e).EvidenceLines, "\n")
	want := "worker · demo/model\nred on base\nUpstream fix: Plan 2 / fix\nabc\nhttps://github.com/acme/lib/pull/42"
	if got != want {
		t.Fatalf("hold event details = %q, want %q", got, want)
	}
}
