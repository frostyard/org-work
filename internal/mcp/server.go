// Package mcp exposes the ledger over MCP stdio. Capabilities and acting
// identity are fixed before the client connects; there is no role switch tool.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frostyard/org-work/internal/coordinator"
	"github.com/frostyard/org-work/internal/ledger"
)

// Serve retains the provider-only identity of legacy stdio launches.
func Serve(ctx context.Context, s *ledger.Store, role, actor, provider string) error {
	return ServeConfigured(ctx, s, role, actor, provider, "", nil)
}

// ServeConfigured runs one stdio server with capabilities, model identity and
// the active assignment roster fixed by trusted launch configuration.
func ServeConfigured(ctx context.Context, s *ledger.Store, role, actor, provider, model string, roster map[string]string) error {
	srv, err := newServer(s, role, actor, provider, model, roster)
	if err != nil {
		return err
	}
	return srv.Run(ctx, &sdk.StdioTransport{})
}

type noArgs struct{}

type proposal struct {
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
}

type target struct {
	Plan int64  `json:"plan"`
	Key  string `json:"key"`
}

type assignment struct {
	target
	Implementer string `json:"implementer"`
	Reason      string `json:"reason"`
	Replace     bool   `json:"replace,omitempty"`
}

func (a assignment) validate() error {
	if strings.TrimSpace(a.Reason) == "" || strings.TrimSpace(a.Implementer) == "" {
		return errors.New("implementer and reason must not be blank")
	}
	return a.target.validate()
}

type patch struct {
	target
	SHA string `json:"sha"`
}

// Omission is the legacy contract. Explicit null, zero or a malformed ID
// must never silently turn an attempt-bound write into a legacy verdict.
type reviewAttempt int64

func (a *reviewAttempt) UnmarshalJSON(data []byte) error {
	var id int64
	if err := json.Unmarshal(data, &id); err != nil || id <= 0 {
		return errors.New("positive review attempt required")
	}
	*a = reviewAttempt(id)
	return nil
}

type review struct {
	patch
	Passed  bool          `json:"passed"`
	Notes   string        `json:"notes"`
	Attempt reviewAttempt `json:"attempt,omitempty"`
}

type blockedReview struct {
	patch
	Attempt   int64  `json:"attempt"`
	Reason    string `json:"reason"`
	Missing   string `json:"missing"`
	Completed string `json:"completed"`
	Requires  string `json:"requires"`
}

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
var shaPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

func (t target) validate() error {
	if t.Plan <= 0 || !keyPattern.MatchString(t.Key) {
		return errors.New("expected a positive plan ID and valid step key")
	}
	return nil
}

func (p patch) validate() error {
	if !shaPattern.MatchString(p.SHA) {
		return errors.New("sha must be 40 lowercase hexadecimal characters")
	}
	return p.target.validate()
}

func (r review) validate() error {
	if strings.TrimSpace(r.Notes) == "" {
		return errors.New("notes must not be blank")
	}
	return r.patch.validate()
}

func (p proposal) validate() error {
	if strings.TrimSpace(p.Title) == "" || strings.TrimSpace(p.Evidence) == "" {
		return errors.New("title and evidence must not be blank")
	}
	return nil
}

// SDK-generated object schemas enforce required fields, exact names/types and
// no extra properties (including actor/provider). Use text content for the
// wire result: raw text for acknowledgements and one JSON document otherwise.
func add[In, Out any](srv *sdk.Server, name, description string, call func(context.Context, In) (Out, error)) {
	sdk.AddTool(srv, &sdk.Tool{Name: name, Description: description}, func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, any, error) {
		// SDK v1.4.0 applies JSON Schema via map[string]any, which can round
		// numbers. Read the original integer, never a rounded plan ID.
		if len(req.Params.Arguments) > 0 {
			if err := json.Unmarshal(req.Params.Arguments, &in); err != nil {
				return nil, nil, err
			}
		}
		if v, ok := any(in).(interface{ validate() error }); ok {
			if err := v.validate(); err != nil {
				return nil, nil, err
			}
		}
		out, err := call(ctx, in)
		if err != nil {
			return nil, nil, err
		}
		text, ok := any(out).(string)
		if !ok {
			b, err := json.Marshal(out)
			if err != nil {
				return nil, nil, err
			}
			text = string(b)
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: text}}}, nil, nil
	})
}

// A model is the full canonical name; it may contain further slashes.
func modelProvider(model string) (string, error) {
	p, name, ok := strings.Cut(model, "/")
	if !ok || p == "" || name == "" || strings.ContainsAny(model, " \t\r\n") {
		return "", fmt.Errorf("expected a canonical provider/model, got %q", model)
	}
	return p, nil
}

func newServer(s *ledger.Store, role, actor, provider, model string, roster map[string]string) (*sdk.Server, error) {
	switch role {
	case "observer", "owner", "coder", "reviewer", "coordinator", "orchestrator":
	default:
		return nil, fmt.Errorf("unknown MCP role %q", role)
	}
	actor, provider = strings.TrimSpace(actor), strings.TrimSpace(provider)
	if actor == "" || (role != "observer" && actor == "observer") {
		return nil, fmt.Errorf("role %q requires its own actor", role)
	}
	if (role == "coder" || role == "reviewer") && provider == "" {
		return nil, fmt.Errorf("role %q requires a provider", role)
	}
	if model != "" {
		p, err := modelProvider(model)
		if err != nil || p != provider {
			return nil, fmt.Errorf("model %q does not match provider %q", model, provider)
		}
	}
	if role == "orchestrator" {
		roster = maps.Clone(roster)
		for implementer, m := range roster {
			if _, err := modelProvider(m); err != nil {
				return nil, fmt.Errorf("implementer %q: %w", implementer, err)
			}
		}
	}
	srv := sdk.NewServer(&sdk.Implementation{Name: "org-work", Version: "1"}, nil)
	add(srv, "board", "Read a consistent snapshot of plans, steps and limits.", func(ctx context.Context, _ noArgs) (ledger.Board, error) {
		return s.Board(ctx)
	})
	if role == "orchestrator" || role == "coder" || role == "reviewer" {
		add(srv, "step_context", "Read the approved scope, exact board step, gates and open review attempt in one snapshot.", func(ctx context.Context, a target) (ledger.StepContext, error) {
			c, err := s.StepContext(ctx, a.Plan, a.Key)
			if role != "orchestrator" {
				c.Reservations = slices.DeleteFunc(c.Reservations, func(r ledger.Reservation) bool { return r.Actor != actor })
			}
			return c, err
		})
	}
	switch role {
	case "owner":
		add(srv, "propose", "Propose a plan for human acceptance.", func(ctx context.Context, a proposal) (int64, error) {
			return s.Propose(ctx, actor, a.Title, a.Evidence)
		})
	case "orchestrator":
		add(srv, "assign_implementer", "Select an active implementer for a step; set replace to change an existing assignment.", func(ctx context.Context, a assignment) (string, error) {
			m, ok := roster[a.Implementer]
			if !ok {
				return "", fmt.Errorf("unknown or inactive implementer %q", a.Implementer)
			}
			p, _, _ := strings.Cut(m, "/") // validated at launch
			return "Recorded", s.Assign(ctx, a.Plan, a.Key, actor, a.Implementer, p, m, a.Reason, a.Replace)
		})
	case "coder":
		add(srv, "claim", "Claim or recover your assignment for a code step.", func(ctx context.Context, a target) (claimRow, error) {
			step, err := s.ClaimWithModel(ctx, a.Plan, a.Key, actor, provider, model)
			if err != nil {
				return claimRow{}, err
			}
			return claimResult(step)
		})
		add(srv, "submit_patch", "Submit an assigned step's commit for independent review.", func(ctx context.Context, a patch) (string, error) {
			return "Recorded", s.SubmitWithIdentity(ctx, a.Plan, a.Key, actor, provider, model, a.SHA)
		})
	case "reviewer":
		add(srv, "review", "Record an independent verdict on the exact commit. Supply the attempt from step_context at handoff.", func(ctx context.Context, a review) (string, error) {
			if a.Attempt != 0 {
				return "Recorded", s.ReviewAt(ctx, a.Plan, a.Key, actor, provider, a.SHA, int64(a.Attempt), a.Passed, a.Notes)
			}
			return "Recorded", s.Review(ctx, a.Plan, a.Key, actor, provider, a.SHA, a.Passed, a.Notes)
		})
		add(srv, "review_blocked", "Close this exact attempt without a verdict. Describe the obstacle, missing evidence, completed checks and unblock condition.", func(ctx context.Context, a blockedReview) (string, error) {
			return "Recorded", s.ReviewBlocked(ctx, a.Plan, a.Key, actor, provider, a.SHA, a.Attempt, a.Reason, a.Missing, a.Completed, a.Requires)
		})
	case "coordinator":
		c := coordinator.New()
		add(srv, "due_work", "List integrated steps awaiting reconciliation in board order.", func(ctx context.Context, _ noArgs) ([]ledger.Step, error) {
			b, err := s.Board(ctx)
			if err != nil {
				return nil, err
			}
			due := make([]ledger.Step, 0)
			for _, step := range b.Steps {
				if step.Integration != nil && (step.State == "reviewed" || step.State == "ci" || step.State == "ready-for-human") {
					due = append(due, step)
				}
			}
			return due, nil
		})
		add(srv, "reconcile_step", "Verify an integrated step and advance at most one stage.", func(ctx context.Context, a target) (any, error) {
			return c.Reconcile(ctx, s, actor, a.Plan, a.Key)
		})
	}
	return srv, nil
}

// claimRow is the stored-row contract, deliberately distinct from a board
// row: deps is embedded JSON text, and derived board fields aren't included.
type claimRow struct {
	Plan     int64   `json:"plan"`
	Key      string  `json:"key"`
	Repo     string  `json:"repo"`
	Brief    string  `json:"brief"`
	Done     string  `json:"done"`
	Deps     string  `json:"deps"`
	Kind     string  `json:"kind"`
	State    string  `json:"state"`
	Coder    *string `json:"coder"`
	Provider *string `json:"provider"`
	SHA      *string `json:"sha"`
	PR       *string `json:"pr"`
}

func claimResult(s ledger.Step) (claimRow, error) {
	deps := s.Deps
	if deps == nil {
		deps = []string{}
	}
	b, err := json.Marshal(deps)
	return claimRow{Plan: s.Plan, Key: s.Key, Repo: s.Repo, Brief: s.Brief, Done: s.Done, Deps: string(b), Kind: s.Kind, State: s.State, Coder: s.Coder, Provider: s.Provider, SHA: s.SHA, PR: s.PR}, err
}
