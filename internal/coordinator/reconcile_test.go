package coordinator_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"github.com/frostyard/org-work/internal/coordinator"
	"github.com/frostyard/org-work/internal/ledger"
)

var ctx = context.Background()

type fixture struct {
	db string
	s  *ledger.Store
	p  int64
	g  *github
	c  *coordinator.Client
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func setup(t *testing.T) *fixture {
	t.Helper()
	t.Setenv("GH_TOKEN", "dummy-test-token")
	t.Setenv("GITHUB_TOKEN", "wrong-fallback")
	f := &fixture{db: filepath.Join(t.TempDir(), "db.sqlite3"), g: newGithub(t)}
	var err error
	f.s, err = ledger.Open(f.db)
	must(t, err)
	t.Cleanup(func() { f.s.Close() })
	f.c = coordinator.NewWithTransport(route{server: f.g.server.URL})
	f.p, err = f.s.Propose(ctx, "author", "title", "evidence")
	must(t, err)
	must(t, f.s.AcceptBatch(ctx, []int64{f.p}))
	integration := doc{"head": branch, "base": "main", "check": "contract CI", "artifact": "proof", "path": path, "content": contract, "label": label}
	manifest, err := json.Marshal([]doc{
		{"key": "build", "repo": repo, "brief": brief, "done": approvedDone, "deps": []string{}, "integration": integration},
		{"key": "consumer", "repo": "acme/app", "brief": "consume", "done": "consumed", "deps": []string{"build"}, "integration": integration},
		{"key": "ordinary", "repo": "acme/app", "brief": "test", "done": "tested", "deps": []string{}},
	})
	must(t, err)
	must(t, f.s.ApproveBatch(ctx, []ledger.Approval{{Plan: f.p, Revision: "https://github.com/acme/spec/blob/" + headSHA + "/plan.md", Manifest: manifest}}))
	return f
}
func (f *fixture) review(t *testing.T) {
	t.Helper()
	_, err := f.s.Claim(ctx, f.p, "build", "coder", "alpha")
	must(t, err)
	must(t, f.s.Submit(ctx, f.p, "build", "coder", headSHA))
	must(t, f.s.Review(ctx, f.p, "build", "reviewer", "beta", headSHA, true, "reviewed"))
}
func (f *fixture) row(t *testing.T, key string) ledger.Step {
	t.Helper()
	b, err := f.s.Board(ctx)
	must(t, err)
	for _, s := range b.Steps {
		if s.Key == key {
			return s
		}
	}
	t.Fatalf("missing row %s", key)
	return ledger.Step{}
}
func (f *fixture) expect(t *testing.T, key, status, state string) map[string]string {
	t.Helper()
	v, err := f.c.Reconcile(ctx, f.s, "coordinator", f.p, key)
	must(t, err)
	b, err := json.Marshal(v)
	must(t, err)
	var r map[string]string
	must(t, json.Unmarshal(b, &r))
	if r["status"] != status || r["state"] != state {
		t.Fatalf("expected %s/%s; got %s", status, state, b)
	}
	switch status {
	case "blocked", "waiting":
		if len(r) != 3 || r["reason"] == "" {
			t.Fatalf("invalid result %s", b)
		}
	case "advanced":
		if len(r) != 4 || r["pr"] != prURL || r["evidence"] == "" {
			t.Fatalf("invalid advance: %s", b)
		}
	case "done":
		if len(r) != 2 {
			t.Fatalf("invalid done: %s", b)
		}
	}
	return r
}
func TestLocalSelectionAndAuth(t *testing.T) {
	f := setup(t)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	if _, err := f.c.Reconcile(ctx, f.s, "coord", f.p, "unknown"); err == nil {
		t.Fatal("unknown step accepted")
	}
	f.expect(t, "ordinary", "blocked", "queued")
	if r := f.expect(t, "consumer", "waiting", "queued"); r["reason"] != "Waiting for build" {
		t.Fatal(r)
	}
	f.expect(t, "build", "waiting", "queued")
	f.review(t)
	f.expect(t, "build", "blocked", "reviewed")
	f.g.edit(func(g *github) {
		if g.requests != 0 {
			t.Fatal("unexpected API call")
		}
	})
	t.Setenv("GITHUB_TOKEN", "dummy-test-token")
	if f.expect(t, "build", "advanced", "ci")["evidence"] != prURL {
		t.Fatal("wrong PR proof")
	}
}

// Run the actual coordinator in a fresh process. Abrupt termination occurs
// after GitHub has committed the POST, before the coordinator sees the response.
func TestCrashHelper(t *testing.T) {
	if os.Getenv("OW_TEST_CHILD") != "1" {
		t.Skip("helper process")
	}
	db, err := ledger.Open(os.Getenv("OW_TEST_DB"))
	must(t, err)
	defer db.Close()
	p, err := strconv.ParseInt(os.Getenv("OW_TEST_PLAN"), 10, 64)
	must(t, err)
	rt := route{server: os.Getenv("OW_TEST_SERVER"), received: func(r *http.Request, resp *http.Response) {
		if resp.StatusCode/100 == 2 && r.Method == "POST" && r.URL.Path == os.Getenv("OW_TEST_CRASH") {
			os.Exit(73)
		}
	}}
	v, err := coordinator.NewWithTransport(rt).Reconcile(ctx, db, "coordinator", p, "build")
	must(t, err)
	t.Fatalf("did not interrupt after write: %+v", v)
}
func (f *fixture) interrupt(t *testing.T, endpoint string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCrashHelper$")
	cmd.Env = append(os.Environ(), "OW_TEST_CHILD=1", "OW_TEST_DB="+f.db, "OW_TEST_PLAN="+strconv.FormatInt(f.p, 10), "OW_TEST_SERVER="+f.g.server.URL, "OW_TEST_CRASH=/repos/"+repo+endpoint)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 73 {
		t.Fatalf("child: %v: %s", err, out)
	}
}
func TestInterruptedWritesAndRelease(t *testing.T) {
	f := setup(t)
	f.review(t)
	f.interrupt(t, "/pulls")
	if r := f.row(t, "build"); r.State != "reviewed" || r.PR != nil {
		t.Fatal("crash committed local PR")
	}
	f.expect(t, "build", "advanced", "ci")
	f.interrupt(t, "/issues/7/labels")
	if r := f.row(t, "build"); r.State != "ci" {
		t.Fatal("crash committed local green")
	}
	f.g.edit(func(g *github) { g.redirect = true })
	green := f.expect(t, "build", "advanced", "ready-for-human")
	var ci doc
	must(t, json.Unmarshal([]byte(green["evidence"]), &ci))
	if !reflect.DeepEqual(ci, doc{"check": 51., "run": 73., "attempt": 2., "artifact": 61., "label": label}) {
		t.Fatalf("bad green evidence: %v", ci)
	}
	f.expect(t, "build", "waiting", "ready-for-human")
	if got := f.row(t, "consumer").Blockers; !reflect.DeepEqual(got, []string{"Waiting for build"}) {
		t.Fatal(got)
	}
	f.g.edit(func(g *github) { g.merge() })
	done := f.expect(t, "build", "advanced", "done")
	var merge doc
	must(t, json.Unmarshal([]byte(done["evidence"]), &merge))
	if !reflect.DeepEqual(merge, doc{"merge": mergeSHA, "default_head": tipSHA, "merged_by": "human"}) {
		t.Fatal(merge)
	}
	f.g.edit(func(g *github) {
		if g.creates != 1 || g.adds != 1 || g.downloads != 2 || g.originLeak || g.reads["GET /contents/"+path] != 2 {
			t.Fatalf("unexpected writes/downloads/contents/leak: %d/%d/%d/%d/%t", g.creates, g.adds, g.downloads, g.reads["GET /contents/"+path], g.originLeak)
		}
	})
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	f.expect(t, "build", "done", "done")
	if len(f.row(t, "consumer").Blockers) != 0 {
		t.Fatal("dependent not released")
	}
	_, err := f.s.Claim(ctx, f.p, "consumer", "consumer-coder", "alpha")
	must(t, err)
	events, err := f.s.History(ctx, f.p)
	must(t, err)
	var actions []string
	for _, e := range events {
		if e.Actor == "coordinator" {
			actions = append(actions, e.Action)
			var data []string
			must(t, json.Unmarshal([]byte(e.Evidence), &data))
			expected := map[string]string{"pr": prURL, "green": green["evidence"], "merged": done["evidence"]}
			if !reflect.DeepEqual(data, []string{headSHA, expected[e.Action]}) {
				t.Fatal(data)
			}
		}
	}
	if !reflect.DeepEqual(actions, []string{"pr", "green", "merged"}) {
		t.Fatal(actions)
	}
}

func TestInvalidPREvidence(t *testing.T) {
	cases := map[string]func(*github){"tip": func(g *github) { g.exists = false; g.headTip = tipSHA }, "closed-unmerged": func(g *github) { g.pr["state"] = "closed" }, "ambiguous": func(g *github) { g.prs = []doc{{"number": 7}, {"number": 8}} }, "fork": func(g *github) { g.pr["head"].(doc)["repo"] = doc{"full_name": "other/library"} }, "base-repo": func(g *github) { g.pr["base"].(doc)["repo"] = doc{"full_name": "other/library"} }, "head-name": func(g *github) { g.pr["head"].(doc)["ref"] = "other" }, "base-name": func(g *github) { g.pr["base"].(doc)["ref"] = "other" }, "head-sha": func(g *github) { g.pr["head"].(doc)["sha"] = mergeSHA }, "url": func(g *github) { g.pr["html_url"] = prURL + "?other" }, "wrong-number": func(g *github) { g.pr["html_url"] = "https://github.com/acme/library/pull/1" }, "request-error": func(g *github) { g.failRequest = "GET /pulls/7" }, "page-cap": func(g *github) { g.fullPages = true }}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.review(t)
			f.g.edit(func(g *github) { g.exists = true; alter(g) })
			f.expect(t, "build", "blocked", "reviewed")
			if r := f.row(t, "build"); r.State != "reviewed" || r.PR != nil {
				t.Fatal("invalid PR recorded")
			}
			f.g.edit(func(g *github) {
				if g.creates != 0 || g.adds != 0 || (name == "page-cap" && g.reads["GET /pulls"] != 100) {
					t.Fatal("unexpected writes or page count")
				}
			})
		})
	}
}
