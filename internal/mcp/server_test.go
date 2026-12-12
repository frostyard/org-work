package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/frostyard/org-work/internal/ledger"
)

func TestLaunchRejectsInvalidIdentity(t *testing.T) {
	for _, tc := range [][3]string{
		{"unknown", "someone", ""}, {"owner", "observer", ""}, {"coordinator", "  ", ""},
		{"coder", " observer ", "x"}, {"coder", "coder1", "\t"}, {"reviewer", "reviewer1", ""},
	} {
		if _, err := newServer(nil, tc[0], tc[1], tc[2], "", nil); err == nil {
			t.Errorf("accepted role/actor/provider %q", tc)
		}
	}
}

// TestStdioChild is invoked as a separate process so clients see the actual
// stdio transport, and reconnecting cannot depend on in-process state.
func TestStdioChild(t *testing.T) {
	path := os.Getenv("ORG_WORK_MCP_TEST_DB")
	if path == "" {
		t.Skip("subprocess helper")
	}
	s, err := ledger.Open(path)
	if err == nil {
		ctx := context.Background()
		role, actor, provider := os.Getenv("ORG_WORK_MCP_TEST_ROLE"), os.Getenv("ORG_WORK_MCP_TEST_ACTOR"), os.Getenv("ORG_WORK_MCP_TEST_PROVIDER")
		if raw := os.Getenv("ORG_WORK_MCP_TEST_CONFIG"); raw != "" {
			var cfg launchConfig
			err = json.Unmarshal([]byte(raw), &cfg)
			if err == nil {
				err = ServeConfigured(ctx, s, role, actor, provider, cfg.Model, cfg.Roster)
			}
		} else {
			err = Serve(ctx, s, role, actor, provider)
		}
		s.Close()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	os.Exit(0) // no test runner output on the protocol stream
}

type launchConfig struct {
	Model  string
	Roster map[string]string
}

func connect(t *testing.T, ctx context.Context, db, role, actor, provider string, tools ...string) *sdk.ClientSession {
	t.Helper()
	return connectConfigured(t, ctx, db, role, actor, provider, nil, tools...)
}

func connectConfigured(t *testing.T, ctx context.Context, db, role, actor, provider string, cfg *launchConfig, tools ...string) *sdk.ClientSession {
	t.Helper()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestStdioChild$")
	cmd.Env = append(os.Environ(), "ORG_WORK_MCP_TEST_DB="+db, "ORG_WORK_MCP_TEST_ROLE="+role, "ORG_WORK_MCP_TEST_ACTOR="+actor, "ORG_WORK_MCP_TEST_PROVIDER="+provider)
	if cfg != nil {
		b, err := json.Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		cmd.Env = append(cmd.Env, "ORG_WORK_MCP_TEST_CONFIG="+string(b))
	}
	cmd.Stderr = os.Stderr
	cl := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := cl.Connect(ctx, &sdk.CommandTransport{Command: cmd}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { session.Close() })
	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, tool := range res.Tools {
		got = append(got, tool.Name)
	}
	slices.Sort(got)
	if !slices.Equal(got, tools) {
		t.Fatalf("%s tools = %v, want %v", role, got, tools)
	}
	return session
}

func call(t *testing.T, ctx context.Context, s *sdk.ClientSession, name string, args any) string {
	t.Helper()
	r, err := s.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(name, err)
	}
	if r.IsError || len(r.Content) != 1 {
		t.Fatalf("%s: unexpected result %+v", name, r)
	}
	text, ok := r.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("%s returned %T, want text", name, r.Content[0])
	}
	return text.Text
}

func rejected(t *testing.T, ctx context.Context, s *sdk.ClientSession, name string, args any) {
	t.Helper()
	r, err := s.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err == nil && !r.IsError {
		t.Fatalf("%s unexpectedly accepted %#v", name, args)
	}
}

func TestStdioContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	db := filepath.Join(t.TempDir(), "pilot.sqlite3")
	s, err := ledger.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })

	obs := connect(t, ctx, db, "observer", "observer", "", "board")
	var board ledger.Board
	if err := json.Unmarshal([]byte(call(t, ctx, obs, "board", nil)), &board); err != nil || board.Plans == nil || board.Steps == nil || board.Limits.ID != 1 {
		t.Fatalf("empty board = %+v, err=%v", board, err)
	}
	rejected(t, ctx, obs, "reconcile_step", target{1, "work"})
	rejected(t, ctx, obs, "board", map[string]string{"actor": "operator"})

	owner := connect(t, ctx, db, "owner", "proposer", "", "board", "propose")
	rejected(t, ctx, owner, "propose", map[string]string{"title": "x", "evidence": " "})
	id, err := strconv.ParseInt(call(t, ctx, owner, "propose", proposal{"Example", "requested"}), 10, 64)
	if err != nil || id <= 0 {
		t.Fatalf("invalid proposal ID %d: %v", id, err)
	}
	if err := s.AcceptBatch(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	const manifest = `[{"key":"work","repo":"org/repo","brief":"Change it","done":"It works","deps":[],"integration":{"head":"feature","base":"main","check":"ci","artifact":"proof","path":"contract","content":"ok\n","label":"ready"}},{"key":"other","repo":"org/other","brief":"Other","done":"Done","deps":[]}]`
	sha := strings.Repeat("a", 40)
	if err := s.ApproveBatch(ctx, []ledger.Approval{{Plan: id, Revision: "https://github.com/org/plans/blob/" + sha + "/plan.md", Manifest: json.RawMessage(manifest)}}); err != nil {
		t.Fatal(err)
	}
	coord := connect(t, ctx, db, "coordinator", "bot", "", "board", "due_work", "reconcile_step")
	if got := call(t, ctx, coord, "due_work", nil); got != "[]" {
		t.Fatalf("empty due_work = %s", got)
	}
	for key, want := range map[string]string{"work": "waiting", "other": "blocked"} {
		var result struct{ Status string }
		if err := json.Unmarshal([]byte(call(t, ctx, coord, "reconcile_step", target{id, key})), &result); err != nil || result.Status != want {
			t.Fatalf("reconcile(%s): %+v, %v", key, result, err)
		}
	}
	rejected(t, ctx, coord, "reconcile_step", target{id, "absent"})

	openCoder := func() *sdk.ClientSession {
		return connect(t, ctx, db, "coder", "alice", "A", "board", "claim", "step_context", "submit_patch")
	}
	coder := openCoder()
	for _, args := range []any{
		map[string]any{"plan": id, "key": "work", "actor": "bob"}, map[string]any{"plan": id, "key": "work", "provider": "B"},
		map[string]any{"plan": "1", "key": "work"}, map[string]any{"plan": id, "key": nil}, map[string]any{"key": "work"},
	} {
		rejected(t, ctx, coder, "claim", args)
	}
	item := target{id, "work"}
	claim := call(t, ctx, coder, "claim", item)
	var row map[string]any
	if err := json.Unmarshal([]byte(claim), &row); err != nil || len(row) != 12 || row["deps"] != "[]" || row["state"] != "coding" || row["coder"] != "alice" || row["provider"] != "A" {
		t.Fatalf("claim row = %s, err=%v", claim, err)
	}
	for _, field := range strings.Fields("plan key repo brief done deps kind state coder provider sha pr") {
		if _, ok := row[field]; !ok {
			t.Fatalf("claim row missing %s", field)
		}
	}
	if err := coder.Close(); err != nil {
		t.Fatal(err)
	}
	coder = openCoder()
	if got := call(t, ctx, coder, "claim", item); got != claim {
		t.Fatalf("restart claim = %s, want %s", got, claim)
	}
	p := patch{item, sha}
	rejected(t, ctx, coder, "submit_patch", patch{item, strings.ToUpper(sha)})
	if got := call(t, ctx, coder, "submit_patch", p); got != "Recorded" {
		t.Fatalf("submit_patch text = %q", got)
	}
	reviewer := connect(t, ctx, db, "reviewer", "bob", "B", "board", "review", "review_blocked", "step_context")
	for _, args := range []any{
		map[string]any{"plan": id, "key": "work", "sha": sha, "notes": "ok"},
		map[string]any{"plan": id, "key": "work", "sha": sha, "notes": "ok", "passed": "true"}, review{patch: p, Passed: true, Notes: "\t"},
	} {
		rejected(t, ctx, reviewer, "review", args)
	}
	if got := call(t, ctx, reviewer, "review", review{patch: p, Passed: true, Notes: "looks good"}); got != "Recorded" {
		t.Fatalf("review text = %q", got)
	}
	var due []ledger.Step
	if err := json.Unmarshal([]byte(call(t, ctx, coord, "due_work", nil)), &due); err != nil || len(due) != 1 || due[0].Key != "work" || due[0].State != "reviewed" || due[0].Integration == nil || due[0].Deps == nil || due[0].Blockers == nil {
		t.Fatalf("due_work = %+v, err=%v", due, err)
	}
}
