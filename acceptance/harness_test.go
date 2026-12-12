// Package acceptance_test exercises only published process and wire interfaces.
package acceptance_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var binary string

func TestMain(m *testing.M) { os.Exit(run(m)) }
func run(m *testing.M) int {
	dir, err := os.MkdirTemp("", "org-work-acceptance-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	binary = filepath.Join(dir, "org-work")
	cmd := exec.Command("go", "build", "-o", binary, "../cmd/org-work")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return m.Run()
}

type obj = map[string]any

const revision = "https://github.com/acme/plans/blob/0123456789abcdef0123456789abcdef01234567/roadmap.md"

var a, b, c = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)

const pr = "https://github.com/acme/lib/pull/12"

type world struct {
	t       *testing.T
	dir, db string
}

func fresh(t *testing.T) *world {
	dir := t.TempDir()
	return &world{t, dir, filepath.Join(dir, "missing-parent", "board.sqlite3")}
}
func (w *world) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, binary, append([]string{"--db", w.db}, args...)...)
	// Child processes get neither the operator's HOME nor any real GitHub credentials.
	cmd.Env = []string{"HOME=" + w.dir, "PATH=" + os.Getenv("PATH"), "HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1"}
	return cmd
}
func (w *world) cli(success bool, args ...string) []byte {
	w.t.Helper()
	ctx, end := context.WithTimeout(w.t.Context(), 25*time.Second)
	defer end()
	cmd := w.command(ctx, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()
	if success && err != nil {
		w.t.Fatalf("%v: %v: %s", args, err, stderr.String())
	}
	if !success {
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() <= 0 || strings.TrimSpace(stderr.String()) == "" {
			w.t.Fatalf("wanted diagnostic and failed exit for %v: err=%v stderr=%q stdout=%q", args, err, stderr.String(), data)
		}
	}
	return data
}
func decode[T any](t *testing.T, data []byte) T {
	t.Helper()
	var x T
	if err := json.Unmarshal(data, &x); err != nil {
		t.Fatalf("decode %q: %v", data, err)
	}
	return x
}
func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %#v\nwant %#v", got, want)
	}
}
func (w *world) ok(args ...string) {
	w.t.Helper()
	equal(w.t, decode[obj](w.t, w.cli(true, args...)), obj{"recorded": true})
}
func (w *world) bad(args ...string) { w.t.Helper(); w.cli(false, args...) }
func (w *world) file(v any) string {
	w.t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	f, err := os.CreateTemp(w.dir, "manifest-*.json")
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		w.t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		w.t.Fatal(err)
	}
	return f.Name()
}
func step(key, repo string, deps ...string) obj {
	if deps == nil {
		deps = []string{}
	}
	return obj{"key": key, "repo": repo, "deps": deps, "brief": "Implement " + key, "done": "Verify " + key}
}
func manual(key string, deps ...string) obj {
	s := step(key, "acme/lib", deps...)
	s["kind"] = "manual"
	return s
}
func integrated(key string) obj {
	s := step(key, "acme/lib")
	s["integration"] = obj{"head": "patch", "base": "main", "check": "unit", "artifact": "proof", "path": "contract.txt", "content": "v2\n", "label": "ready-for-human"}
	return s
}
func id(p int) string { return strconv.Itoa(p) }
func (w *world) propose() int {
	w.t.Helper()
	return decode[int](w.t, w.cli(true, "propose", "Release", "design reviewed"))
}
func (w *world) plan(steps ...obj) int {
	w.t.Helper()
	p := w.propose()
	w.ok("accept", id(p))
	w.ok("approve", id(p), revision, w.file(steps))
	return p
}
func (w *world) observe(p int, k, action, sha, evidence string) {
	w.t.Helper()
	w.ok("observe", id(p), k, action, sha, evidence)
}

type snapshot struct {
	Plans  []obj `json:"plans"`
	Steps  []obj `json:"steps"`
	Limits obj   `json:"limits"`
}

func (w *world) board() snapshot { w.t.Helper(); return decode[snapshot](w.t, w.cli(true, "board")) }
func (w *world) row(p int, key string) obj {
	w.t.Helper()
	for _, s := range w.board().Steps {
		if s["plan"] == float64(p) && s["key"] == key {
			return s
		}
	}
	w.t.Fatalf("missing row %d/%s", p, key)
	return nil
}
func (w *world) state(p int) string {
	w.t.Helper()
	for _, r := range w.board().Plans {
		if r["id"] == float64(p) {
			return fmt.Sprint(r["state"])
		}
	}
	w.t.Fatalf("missing plan %d", p)
	return ""
}
func (w *world) log(p int) []obj {
	w.t.Helper()
	return decode[[]obj](w.t, w.cli(true, "history", id(p)))
}
func actions(events []obj) []string {
	var result []string
	for _, e := range events {
		result = append(result, e["action"].(string))
	}
	return result
}

type peer struct {
	t         *testing.T
	session   *mcp.ClientSession
	closeOnce sync.Once
}

func (w *world) agent(role, actor, provider string) *peer {
	w.t.Helper()
	args := []string{"mcp"}
	if role != "" {
		args = append(args, "--role", role)
	}
	if actor != "" {
		args = append(args, "--actor", actor)
	}
	if provider != "" {
		args = append(args, "--provider", provider)
	}
	cmd := w.command(w.t.Context(), args...)
	cmd.Stderr = os.Stderr
	ctx, end := context.WithTimeout(w.t.Context(), 20*time.Second)
	defer end()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "acceptance", Version: "1"}, nil).Connect(ctx, &mcp.CommandTransport{Command: cmd}, nil)
	if err != nil {
		w.t.Fatalf("connect %s: %v", role, err)
	}
	s := &peer{t: w.t, session: session}
	w.t.Cleanup(s.close)
	return s
}
func (s *peer) close() { s.closeOnce.Do(func() { _ = s.session.Close() }) }
func (s *peer) request(name string, args obj) (*mcp.CallToolResult, error) {
	ctx, end := context.WithTimeout(s.t.Context(), 25*time.Second)
	defer end()
	if args == nil {
		args = obj{}
	}
	return s.session.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
}
func value(t *testing.T, r *mcp.CallToolResult) any {
	t.Helper()
	if len(r.Content) == 1 {
		if text, ok := r.Content[0].(*mcp.TextContent); ok {
			var v any
			if err := json.Unmarshal([]byte(text.Text), &v); err == nil {
				return v
			}
			return text.Text
		}
	}
	if r.StructuredContent != nil {
		return r.StructuredContent
	}
	t.Fatalf("missing tool result: %#v", r)
	return nil
}
func (s *peer) call(name string, args obj) any {
	s.t.Helper()
	r, err := s.request(name, args)
	if err != nil {
		s.t.Fatalf("%s(%v): %v", name, args, err)
	}
	if r.IsError {
		s.t.Fatalf("%s(%v): %v", name, args, r.Content)
	}
	return value(s.t, r)
}

// A crashed server or timed-out request is not a valid authorization rejection.
func rejected(t *testing.T, name string, r *mcp.CallToolResult, err error) bool {
	t.Helper()
	if err != nil {
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) {
			t.Fatalf("%s transport failed: %v", name, err)
		}
		return true
	}
	return r.IsError
}
func (s *peer) denied(name string, args obj) {
	s.t.Helper()
	r, err := s.request(name, args)
	if !rejected(s.t, name, r, err) {
		s.t.Fatalf("%s(%v) unexpectedly succeeded: %v", name, args, r.Content)
	}
}
func target(p int, k string) obj     { return obj{"plan": p, "key": k} }
func patch(p int, k, sha string) obj { r := target(p, k); r["sha"] = sha; return r }
func review(p int, k, sha string, passed bool) obj {
	r := patch(p, k, sha)
	r["passed"] = passed
	r["notes"] = "independent checks"
	return r
}
func (s *peer) submit(p int, k, sha string) {
	s.t.Helper()
	equal(s.t, s.call("submit_patch", patch(p, k, sha)), "Recorded")
}
func (s *peer) review(p int, k, sha string, passed bool) {
	s.t.Helper()
	equal(s.t, s.call("review", review(p, k, sha, passed)), "Recorded")
}
