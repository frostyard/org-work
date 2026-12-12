package dashboard

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/ledger"
)

func TestRecoveryProjection(t *testing.T) {
	required := true
	for _, tc := range []struct {
		action, state, badge, event, label, preferred string
	}{
		{"park", "parked", "Parked", "parked", "Step parked", ""},
		{"safety-hold", "parked", "Safety hold", "safety-held", "Safety hold applied", ""},
		{"release", "queued", "Queued · Waiting for worker", "released", "Step released to queue", ""},
		{"reassign", "queued", "Queued · Waiting for worker", "reassignment-requested", "Reassignment requested", "implementer-new"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			recovery := ledger.Recovery{
				Action: tc.action, Reason: "Operator <note>", Preferred: tc.preferred,
				Previous: ledger.Assignment{Actor: "implementer-old", Model: "demo/old"},
			}
			data, err := json.Marshal(recovery)
			if err != nil {
				t.Fatal(err)
			}
			st := ledger.Step{Plan: 1, Key: "build", Kind: "code", State: tc.state, Recovery: &recovery}
			v := project(ledger.DashboardSnapshot{
				Board:               ledger.Board{Plans: []ledger.Plan{{ID: 1, State: "approved"}}, Steps: []ledger.Step{st}},
				AssignmentsRequired: &required,
				Activity:            []ledger.Event{{Plan: 1, Step: &st.Key, Actor: "operator", Action: tc.event, Evidence: string(data)}},
			})
			if v.Active != 0 || v.Blocked+v.Queued != 1 || (v.Blocked == 1) != (tc.state == "parked") || v.Plans[0].Steps[0].Status.Label != tc.badge {
				t.Fatalf("wrong status or capacity: %+v", v)
			}
			var out bytes.Buffer
			if err := pages.ExecuteTemplate(&out, "work", v); err != nil {
				t.Fatal(err)
			}
			html := out.String()
			requireText(t, html, tc.label, "Previous worker</dt><dd>implementer-old", "Recovery reason</dt><dd>Operator &lt;note&gt;", "No worker selected", "Previous worker: implementer-old")
			if strings.Contains(html, "<note>") {
				t.Fatal("unescaped recovery reason")
			}
			if tc.state == "parked" {
				requireText(t, html, "No active work slot used", "No active claim")
				if strings.Contains(html, "Waiting for orchestrator selection") {
					t.Fatal("parked step shown as awaiting selection")
				}
			} else {
				requireText(t, html, "Waiting for orchestrator selection")
			}
			if tc.action == "safety-hold" {
				requireText(t, html, "Cannot be released or reassigned")
			}
			if tc.preferred != "" {
				requireText(t, html, "Required next worker</dt><dd>"+tc.preferred)
			}
		})
	}
}
