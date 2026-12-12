// Command org-work serves the human CLI, read-only dashboard, role-scoped MCP, and CI wake check.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/frostyard/org-work/internal/dashboard"
	"github.com/frostyard/org-work/internal/ledger"
	"github.com/frostyard/org-work/internal/mcp"
)

const recoverUsage = `recover PLAN KEY EXPECTED_EVENT ACTION REASON [TARGET]
      Operator only. Use the latest event ID for KEY from history PLAN.
      ACTION: park, safety-hold, release, or reassign. Only reassign takes an implementer-* TARGET.
      Safety holds cannot be released or reassigned. Returning to queue does not select or claim.`

const queueHoldUsage = `hold-assignment PLAN KEY EVENT REASON
  hold-ci PLAN KEY EVENT SHA PR REASON [FIX_PLAN FIX_KEY]
  resume-held PLAN KEY EVENT REASON
      Operator only. Verify the task has stopped on the host before holding it.
      Use the latest event ID for KEY from history PLAN. CI rework requires a new head.`

const pauseUsage = `pause PLAN KEY EVENT PHASE SHA_OR_DASH REASON
  unpause PLAN KEY EVENT REASON
      Operator only. Verify work has stopped. Use the latest event ID for KEY from history PLAN.
      PHASE is the current step state. Use - only when there is no submitted SHA.
      Unpause restores the same phase and binding; use the new paused event ID.`

const usage = `Usage: org-work [--db PATH] COMMAND [ARGS]

  propose TITLE EVIDENCE
  accept PLAN                          accept-batch PLAN [PLAN ...]
  approve PLAN REVISION MANIFEST_FILE  approve-batch BATCH_FILE
  board                                history PLAN
  limits ACTIVE BRANCHES HUMAN         verify-manual PLAN KEY EVIDENCE
  ` + recoverUsage + `
  ` + queueHoldUsage + `
  ` + pauseUsage + `
  observe PLAN KEY pr|green|merged SHA EVIDENCE
  ci-wake                              require-assignments
  dashboard [--addr HOST:PORT]         (default 0.0.0.0:8080; read-only)
  mcp [--role observer|owner|coder|reviewer|coordinator|orchestrator]
      [--actor NAME] [--provider NAME] [--model PROVIDER/MODEL] [--roster FILE]

Only the operator approves work. Batch approvals name each accepted plan explicitly.
See README.md for the batch format and role/host security boundaries.`

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "org-work:", err)
		os.Exit(1)
	}
}
func positive(s string) (int64, error) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("expected a positive integer, got %q", s)
	}
	return n, nil
}
func run(ctx context.Context, args []string, out io.Writer) error {
	f := flag.NewFlagSet("org-work", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	path := f.String("db", "", "ledger path")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(out, usage)
			return nil
		}
		return err
	}
	rest := f.Args()
	if len(rest) == 0 {
		return errors.New(usage)
	}
	cmd, args := rest[0], rest[1:]
	if cmd == "help" {
		fmt.Fprintln(out, usage)
		return nil
	}
	if *path == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		*path = filepath.Join(home, ".local", "state", "org-work", "pilot.sqlite3")
	}
	if cmd == "dashboard" {
		fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
		fs.SetOutput(out)
		addr := fs.String("addr", dashboard.DefaultAddr, "HTTP listen address")
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil
			}
			return err
		}
		if fs.NArg() != 0 || *addr == "" {
			return errors.New("expected dashboard [--addr HOST:PORT]")
		}
		return dashboard.Serve(ctx, *path, *addr, out)
	}
	open := ledger.Open
	var role, actor, provider, model, rosterFile string
	var roster map[string]string
	switch cmd {
	case "board", "ci-wake", "history":
		open = ledger.OpenReader
	case "mcp":
		fs := flag.NewFlagSet("mcp", flag.ContinueOnError)
		fs.StringVar(&role, "role", "observer", "MCP role")
		fs.StringVar(&actor, "actor", "observer", "fixed actor identity")
		fs.StringVar(&provider, "provider", "", "fixed model provider")
		fs.StringVar(&model, "model", "", "fixed configured model ID")
		fs.StringVar(&rosterFile, "roster", "", "operator-controlled implementer to model map (orchestrator only)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("unexpected positional arguments for mcp")
		}
		if role == "orchestrator" {
			var err error
			roster, err = loadRoster(rosterFile)
			if err != nil {
				return err
			}
		} else if rosterFile != "" {
			return errors.New("--roster is for the orchestrator only")
		}
		if role == "observer" {
			open = ledger.OpenReader
		}
	}
	s, err := open(*path)
	if err != nil {
		return err
	}
	defer s.Close()
	argc := func(n int) error {
		if len(args) != n {
			return fmt.Errorf("%s expects %d arguments (got %d)", cmd, n, len(args))
		}
		return nil
	}
	var result any = struct {
		Recorded bool `json:"recorded"`
	}{true}
	switch cmd {
	case "mcp":
		return mcp.ServeConfigured(ctx, s, role, actor, provider, model, roster)
	case "require-assignments":
		if err = argc(0); err != nil {
			return err
		}
		err = s.RequireAssignments(ctx)
	case "board", "ci-wake":
		if err = argc(0); err != nil {
			return err
		}
		b, e := s.Board(ctx)
		if e != nil {
			return e
		}
		result = b
		if cmd == "ci-wake" {
			steps := []ledger.Step{}
			for _, r := range b.Steps {
				if r.State == "ci" {
					steps = append(steps, r)
				}
			}
			result = struct {
				Wake  bool          `json:"wakeAgent"`
				Steps []ledger.Step `json:"steps"`
			}{len(steps) > 0, steps}
		}
	case "propose":
		if err = argc(2); err != nil {
			return err
		}
		result, err = s.Propose(ctx, "operator", args[0], args[1])
	case "accept", "accept-batch":
		if cmd == "accept" {
			if err = argc(1); err != nil {
				return err
			}
		}
		if len(args) == 0 {
			return errors.New("accept-batch requires explicit plan IDs")
		}
		plans := make([]int64, len(args))
		for i, v := range args {
			plans[i], err = positive(v)
			if err != nil {
				return err
			}
		}
		err = s.AcceptBatch(ctx, plans)
	case "approve":
		if err = argc(3); err != nil {
			return err
		}
		p, e := positive(args[0])
		if e != nil {
			return e
		}
		data, e := os.ReadFile(args[2])
		if e != nil {
			return e
		}
		err = s.ApproveBatch(ctx, []ledger.Approval{{Plan: p, Revision: args[1], Manifest: data}})
	case "approve-batch":
		if err = argc(1); err != nil {
			return err
		}
		data, e := os.ReadFile(args[0])
		if e != nil {
			return e
		}
		batch, e := ledger.ParseBatch(data)
		if e != nil {
			return e
		}
		err = s.ApproveBatch(ctx, batch)
	case "limits":
		if err = argc(3); err != nil {
			return err
		}
		var n [3]int
		for i := range n {
			v, e := strconv.Atoi(args[i])
			if e != nil || v < 1 {
				return errors.New("limits must be positive integers")
			}
			n[i] = v
		}
		err = s.SetLimits(ctx, n[0], n[1], n[2])
	case "hold-assignment", "hold-ci", "resume-held", "pause", "unpause":
		help, count := queueHoldUsage, 4
		switch cmd {
		case "hold-ci":
			count = 6
		case "pause":
			help, count = pauseUsage, 6
		case "unpause":
			help = pauseUsage
		}
		if len(args) != count && !(cmd == "hold-ci" && len(args) == 8) {
			return errors.New(help)
		}
		for _, arg := range args {
			if strings.TrimSpace(arg) == "" {
				return errors.New(help)
			}
		}
		p, e := positive(args[0])
		if e != nil {
			return e
		}
		event, e := positive(args[2])
		if e != nil {
			return e
		}
		if cmd == "pause" {
			sha := args[4]
			if sha == "-" {
				sha = ""
			}
			err = s.Pause(ctx, p, args[1], event, args[3], sha, args[5])
			break
		}
		if cmd == "unpause" {
			err = s.Unpause(ctx, p, args[1], event, args[3])
			break
		}
		var sha, pr, fixKey string
		var fixPlan int64
		reason := args[3]
		if cmd == "hold-ci" {
			sha, pr, reason = args[3], args[4], args[5]
			if len(args) == 8 {
				fixPlan, e = positive(args[6])
				if e != nil {
					return e
				}
				fixKey = args[7]
			}
		}
		err = s.QueueHold(ctx, p, args[1], event, cmd, reason, sha, pr, fixPlan, fixKey)
	case "recover":
		if len(args) < 5 || len(args) > 6 {
			return errors.New(recoverUsage)
		}
		p, e := positive(args[0])
		if e != nil {
			return e
		}
		expectedEvent, e := positive(args[2])
		if e != nil {
			return e
		}
		key, action, reason := args[1], args[3], args[4]
		if strings.TrimSpace(key) == "" || strings.TrimSpace(reason) == "" {
			return errors.New("recover requires a step key and reason")
		}
		var target string
		switch action {
		case "park", "safety-hold", "release":
			if len(args) != 5 {
				return errors.New(recoverUsage)
			}
		case "reassign":
			if len(args) != 6 || !implementerID.MatchString(args[5]) {
				return errors.New(recoverUsage)
			}
			target = args[5]
		default:
			return errors.New(recoverUsage)
		}
		err = s.Recover(ctx, p, key, expectedEvent, action, reason, target)
	case "history", "verify-manual", "observe":
		n := map[string]int{"history": 1, "verify-manual": 3, "observe": 5}[cmd]
		if err = argc(n); err != nil {
			return err
		}
		p, e := positive(args[0])
		if e != nil {
			return e
		}
		switch cmd {
		case "history":
			result, err = s.History(ctx, p)
		case "verify-manual":
			err = s.VerifyManual(ctx, p, args[1], args[2])
		case "observe":
			err = s.Observe(ctx, p, args[1], args[2], args[3], args[4], "operator", nil)
		}
	default:
		return fmt.Errorf("unknown command %q; see org-work --help", cmd)
	}
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(result)
}
