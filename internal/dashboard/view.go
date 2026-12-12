package dashboard

import (
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/frostyard/org-work/internal/ledger"
)

type badge struct{ Tone, Icon, Label string }

type boardView struct {
	NewPlans, Active, Queued, Blocked, Human, Complete int
	Limits                                             ledger.Limits
	Policy                                             string
	Plans                                              []planView
	Activity                                           []activityView
}

type planView struct {
	ledger.Plan
	Status badge
	Steps  []stepView
	Done   int
}

type stepView struct {
	ledger.Step
	Status        badge
	Dependencies  []dependency
	CapacityWait  []string
	WorkerWait    string
	OtherBlockers []string
}

type dependency struct {
	Key          string
	Exists, Done bool
}

type activityView struct {
	ledger.Event
	Label, When   string
	EvidenceLines []string
}

func planStatus(state string) badge {
	switch state {
	case "proposed":
		return badge{"neutral", "◇", "Proposed"}
	case "accepted":
		return badge{"human", "◷", "Needs approval"}
	case "approved":
		return badge{"active", "▶", "Approved"}
	case "completed":
		return badge{"good", "✓", "Completed"}
	default:
		return badge{"neutral", "?", "Unknown status"}
	}
}

func stepStatus(st stepView) badge {
	switch st.State {
	case "paused":
		return badge{"blocked", "Ⅱ", "Paused"}
	case "assignment-held":
		return badge{"blocked", "Ⅱ", "Assignment held"}
	case "ci-held":
		return badge{"blocked", "Ⅱ", "CI held"}
	case "ci-rework":
		return badge{"active", "▶", "CI rework · Awaiting new submission"}
	case "parked":
		if st.Recovery != nil && st.Recovery.Action == "safety-hold" {
			return badge{"blocked", "⊘", "Safety hold"}
		}
		return badge{"blocked", "Ⅱ", "Parked"}
	case "queued":
		waiting := false
		for _, dep := range st.Dependencies {
			if !dep.Exists {
				return badge{"blocked", "⊘", "Missing prerequisite"}
			}
			waiting = waiting || !dep.Done
		}
		switch {
		case len(st.OtherBlockers) > 0:
			return badge{"blocked", "⊘", "Blocked"}
		case waiting:
			return badge{"neutral", "◷", "Queued · Waiting for prerequisites"}
		case len(st.CapacityWait) > 0:
			return badge{"neutral", "◷", "Queued · Waiting for capacity"}
		case st.Kind == "manual":
			return badge{"human", "◷", "Needs verification"}
		case st.WorkerWait != "":
			return badge{"neutral", "◷", "Queued · Waiting for worker"}
		default:
			return badge{"neutral", "○", "Queued"}
		}
	case "coding":
		return badge{"active", "▶", "In progress"}
	case "review":
		return badge{"active", "◐", "Needs independent review"}
	case "reviewed":
		return badge{"active", "◐", "Review passed · PR pending"}
	case "ci":
		return badge{"active", "◐", "Waiting for checks"}
	case "ready-for-human":
		return badge{"human", "◷", "Ready for human merge"}
	case "done":
		return badge{"good", "✓", "Done"}
	default:
		return badge{"blocked", "?", "Unknown status"}
	}
}

func project(s ledger.DashboardSnapshot) boardView {
	v := boardView{Limits: s.Board.Limits, Policy: "Not recorded · historical ledger"}
	if s.AssignmentsRequired != nil {
		v.Policy = "Optional · unselected code steps may be claimed"
		if *s.AssignmentsRequired {
			v.Policy = "Required · an orchestrator must select a worker before claim"
		}
	}
	byPlan := make(map[int64][]ledger.Step)
	busy := make(map[string]bool)
	for _, st := range s.Board.Steps {
		byPlan[st.Plan] = append(byPlan[st.Plan], st)
		if (st.State == "coding" || st.State == "ci-rework") && st.Coder != nil {
			busy[*st.Coder] = true
		}
	}
	for _, p := range s.Board.Plans {
		pv := planView{Plan: p, Status: planStatus(p.State)}
		switch p.State {
		case "accepted":
			v.Human++
		case "proposed":
			v.NewPlans++
		}
		states := make(map[string]string)
		for _, st := range byPlan[p.ID] {
			states[st.Key] = st.State
		}
		for _, st := range byPlan[p.ID] {
			sv := stepView{Step: st}
			for _, k := range st.Deps {
				state, exists := states[k]
				sv.Dependencies = append(sv.Dependencies, dependency{Key: k, Exists: exists, Done: state == "done"})
			}
			for _, reason := range st.Blockers {
				if st.Hold != nil && reason == "Held by operator: "+st.Hold.Reason {
					continue // Already displayed with the hold evidence.
				}
				if st.Pause != nil && reason == "Paused by operator: "+st.Pause.Reason {
					continue // Already displayed with the pause evidence.
				}
				// Only known queue gates are routine waits. Don't hide an
				// unfamiliar blocker just because it starts with "Waiting for".
				if key, ok := strings.CutPrefix(reason, "Waiting for "); ok && slices.Contains(st.Deps, key) {
					continue
				}
				if st.State == "queued" {
					switch reason {
					case "Human review queue full", "Active work limit", "Repository branch limit":
						sv.CapacityWait = append(sv.CapacityWait, reason)
						continue
					}
				}
				sv.OtherBlockers = append(sv.OtherBlockers, reason)
			}
			if st.State == "queued" && st.Kind == "code" && len(st.Blockers) == 0 {
				if st.Assignment == nil && (st.Recovery != nil || s.AssignmentsRequired != nil && *s.AssignmentsRequired) {
					sv.WorkerWait = "Waiting for orchestrator selection"
				} else if st.Assignment != nil && busy[st.Assignment.Actor] {
					sv.WorkerWait = "Selected worker is coding another step"
				}
			}
			sv.Status = stepStatus(sv)
			switch sv.Status.Tone {
			case "neutral":
				v.Queued++
			case "active":
				v.Active++
			case "blocked":
				v.Blocked++
			case "human":
				v.Human++
			case "good":
				pv.Done++
				v.Complete++
			}
			pv.Steps = append(pv.Steps, sv)
		}
		v.Plans = append(v.Plans, pv)
	}
	for _, e := range s.Activity {
		v.Activity = append(v.Activity, describe(e))
	}
	return v
}

func describe(e ledger.Event) activityView {
	label := map[string]string{
		"proposed": "Plan proposed", "accepted": "Plan accepted", "approved": "Plan approved",
		"assigned": "Worker selected", "reassigned": "Worker selection changed", "claimed": "Work claimed",
		"parked": "Step parked", "safety-held": "Safety hold applied",
		"paused": "Step paused", "unpaused": "Step unpaused",
		"hold-assignment": "Assignment suspended", "hold-ci": "CI hold applied", "resume-held": "Held step resumed",
		"released": "Step released to queue", "reassignment-requested": "Reassignment requested",
		"submitted": "Patch submitted", "coding": "Changes requested", "reviewed": "Independent review passed",
		"verified": "Manual step verified", "pr": "Pull request recorded", "green": "Checks passed", "merged": "Merge recorded",
	}[e.Action]
	if label == "" {
		label = e.Action
	}
	a := activityView{Event: e, Label: label, When: e.Stamp}
	if stamp, err := time.Parse(time.RFC3339Nano, e.Stamp); err == nil {
		a.When = stamp.UTC().Format("02 Jan 2006 · 15:04:05 UTC")
	}
	if e.Evidence == "" {
		return a
	}
	switch e.Action {
	case "assigned", "reassigned":
		var worker ledger.Assignment
		if json.Unmarshal([]byte(e.Evidence), &worker) == nil && worker.Actor != "" {
			a.EvidenceLines = []string{worker.Actor + " · " + worker.Model, worker.Reason}
			return a
		}
	case "paused", "unpaused":
		var pause ledger.Pause
		if json.Unmarshal([]byte(e.Evidence), &pause) == nil && pause.Phase != "" && pause.Reason != "" {
			a.EvidenceLines = []string{"Phase: " + pause.Phase, pause.Reason}
			return a
		}
	case "hold-assignment", "hold-ci", "resume-held":
		var hold struct {
			ledger.Hold
			Assignment ledger.Assignment `json:"assignment"`
			SHA        string            `json:"sha"`
			PR         string            `json:"pr"`
		}
		if json.Unmarshal([]byte(e.Evidence), &hold) == nil && hold.Reason != "" && hold.Assignment.Actor != "" {
			a.EvidenceLines = []string{hold.Assignment.Actor + " · " + hold.Assignment.Model, hold.Reason}
			if hold.FixPlan != 0 {
				a.EvidenceLines = append(a.EvidenceLines, fmt.Sprintf("Upstream fix: Plan %d / %s", hold.FixPlan, hold.FixKey))
			}
			if hold.PR != "" {
				a.EvidenceLines = append(a.EvidenceLines, hold.SHA, hold.PR)
			}
			return a
		}
	case "parked", "safety-held", "released", "reassignment-requested":
		var recovery ledger.Recovery
		if json.Unmarshal([]byte(e.Evidence), &recovery) == nil && recovery.Reason != "" && recovery.Previous.Actor != "" {
			a.EvidenceLines = []string{"Previous worker: " + recovery.Previous.Actor, recovery.Reason}
			if recovery.Preferred != "" {
				a.EvidenceLines = append(a.EvidenceLines, "Requested worker: "+recovery.Preferred)
			}
			return a
		}
	case "coding", "reviewed", "pr", "green", "merged":
		if json.Unmarshal([]byte(e.Evidence), &a.EvidenceLines) == nil && len(a.EvidenceLines) > 0 {
			return a
		}
	}
	a.EvidenceLines = []string{e.Evidence}
	return a
}

func planID(id int64) string             { return fmt.Sprintf("plan-%d", id) }
func stepID(id int64, key string) string { return fmt.Sprintf("step-%d-%x", id, key) }

// Plain evidence such as a local path or note remains plain text. Do not
// promote relative or non-web URLs (even ones html/template would allow).
func webURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil
}
