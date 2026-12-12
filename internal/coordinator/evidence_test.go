package coordinator_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/frostyard/org-work/internal/coordinator"
)

func TestCIEvidence(t *testing.T) {
	type fault struct {
		name, status string
		alter        func(*github)
	}
	cases := []fault{
		{"no-check", "waiting", func(g *github) { g.checks = nil }},
		{"pending-check", "waiting", func(g *github) { g.checks[0]["status"] = "in_progress" }},
		{"ambiguous-check", "blocked", func(g *github) { g.checks = append(g.checks, g.checks[0]) }},
		{"no-run", "blocked", func(g *github) { g.runs = nil }},
		{"ambiguous-run", "blocked", func(g *github) { g.runs = append(g.runs, g.runs[0]) }},
		{"pending-run", "waiting", func(g *github) { g.runs[0]["status"] = "queued" }},
		{"missing-artifact", "blocked", func(g *github) { g.arts = nil }},
		{"duplicate-artifact-next-page", "blocked", func(g *github) {
			a := g.arts[0]
			for len(g.arts) < 100 {
				g.arts = append(g.arts, doc{"name": "other"})
			}
			g.arts = append(g.arts, a)
		}},
		{"invalid-zip", "blocked", func(g *github) { g.archive = []byte("not a zip") }},
		{"merged-without-label", "blocked", func(g *github) { g.merge() }},
		{"missing-labels-field", "blocked", func(g *github) { delete(g.pr, "labels") }},
		{"label-not-applied", "blocked", func(g *github) { g.skipLabel = true }},
		{"head-changed-on-readback", "blocked", func(g *github) { g.afterLabel = func() { g.pr["head"].(doc)["sha"] = mergeSHA } }},
		{"bound-pr-fetch-error", "blocked", func(g *github) { g.failRequest = "GET /pulls/7" }},
	}
	for k, v := range (doc{"app": doc{"slug": "other-app"}, "head_sha": tipSHA, "name": "wrong", "conclusion": "failure", "check_suite": nil}) {
		cases = append(cases, fault{"check-" + k, "blocked", func(g *github) { g.checks[0][k] = v }})
	}
	for k, v := range (doc{"event": "push", "check_suite_id": 999, "head_sha": tipSHA, "head_branch": "other", "head_repository": doc{"full_name": "evil/lib"}, "pull_requests": []doc{{"number": 4}}, "run_attempt": 0, "run_started_at": nil}) {
		cases = append(cases, fault{"run-" + k, "blocked", func(g *github) { g.runs[0][k] = v }})
	}
	for k, v := range (doc{"expired": true, "size_in_bytes": (8 << 20) + 1, "name": "unrelated", "created_at": "2026-12-09T20:03:00.999Z"}) {
		cases = append(cases, fault{"artifact-" + k, "blocked", func(g *github) { g.arts[0][k] = v }})
	}
	for name, entries := range map[string][][2]string{"bytes": {{path, "v3 Ω\n"}}, "crlf": {{path, "v2 Ω\r\n"}}, "duplicate-path": {{path, contract}, {path, contract}}, "wrong-path": {{"v2.txt", contract}}} {
		b := makeZIP(t, entries...)
		cases = append(cases, fault{"zip-" + name, "blocked", func(g *github) { g.archive = b }})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(t)
			f.review(t)
			f.expect(t, "build", "advanced", "ci")
			f.g.edit(tc.alter)
			before, err := f.s.History(ctx, f.p)
			must(t, err)
			f.expect(t, "build", tc.status, "ci")
			after, err := f.s.History(ctx, f.p)
			must(t, err)
			if !reflect.DeepEqual(before, after) || f.row(t, "build").State != "ci" {
				t.Fatal("unverified check advanced")
			}
			f.g.edit(func(g *github) {
				expected := 0
				if tc.name == "label-not-applied" || tc.name == "head-changed-on-readback" {
					expected = 1
				}
				if g.adds != expected || g.creates != 1 {
					t.Fatalf("unexpected writes: creates %d adds %d", g.creates, g.adds)
				}
			})
		})
	}
}

func TestMergeEvidence(t *testing.T) {
	cases := map[string]func(*github){"absent-label": func(g *github) { g.pr["labels"] = []doc{} }, "bot-merge": func(g *github) { g.pr["merged_by"] = doc{"type": "Bot", "login": "bot"} }, "missing-login": func(g *github) { g.pr["merged_by"] = doc{"type": "User"} }, "bad-merge-sha": func(g *github) { g.pr["merge_commit_sha"] = "short" }, "default-renamed": func(g *github) { g.defaultBranch = "trunk" }, "bad-tip-sha": func(g *github) { g.baseTip = "short" }, "diverged": func(g *github) { g.compare = "diverged" }, "wrong-at-merge": func(g *github) { g.files[mergeSHA]["content"] = "djc=" }, "wrong-at-tip": func(g *github) { g.files[tipSHA]["content"] = "djc=" }, "symlink": func(g *github) { g.files[tipSHA]["type"] = "symlink" }, "submodule": func(g *github) { g.files[mergeSHA]["submodule_git_url"] = "other" }, "invalid-base64": func(g *github) { g.files[mergeSHA]["content"] = "!" }, "bad-encoding": func(g *github) { g.files[mergeSHA]["encoding"] = "none" }, "deleted": func(g *github) { delete(g.files, tipSHA) }}
	for name, alter := range cases {
		t.Run(name, func(t *testing.T) {
			f := setup(t)
			f.review(t)
			f.expect(t, "build", "advanced", "ci")
			f.expect(t, "build", "advanced", "ready-for-human")
			f.g.edit(func(g *github) { g.merge(); alter(g) })
			f.expect(t, "build", "blocked", "ready-for-human")
			if f.row(t, "build").State != "ready-for-human" || len(f.row(t, "consumer").Blockers) == 0 {
				t.Fatal("unverified merge released consumer")
			}
		})
	}
}
func TestAlreadyLabeledMergedAtDefaultTip(t *testing.T) {
	f := setup(t)
	f.review(t)
	f.g.edit(func(g *github) {
		g.exists = true
		g.merge()
		g.pr["labels"] = []doc{{"name": label}}
		g.baseTip = mergeSHA
		g.runs[0]["run_attempt"] = 1
		delete(g.runs[0], "run_started_at")
		delete(g.arts[0], "created_at")
	})
	f.expect(t, "build", "advanced", "ci")
	f.expect(t, "build", "advanced", "ready-for-human")
	f.expect(t, "build", "advanced", "done")
	f.g.edit(func(g *github) {
		if g.creates != 0 || g.adds != 0 || g.reads["GET /contents/"+path] != 1 {
			t.Fatal("unexpected write or duplicate fetch")
		}
	})
}

func TestLocalPatchChangedDuringReconciliation(t *testing.T) {
	f := setup(t)
	f.review(t)
	f.expect(t, "build", "advanced", "ci")
	f.c = coordinator.NewWithTransport(route{server: f.g.server.URL, received: func(r *http.Request, resp *http.Response) {
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/labels") {
			must(t, f.s.Submit(ctx, f.p, "build", "coder", tipSHA))
		}
	}})
	f.expect(t, "build", "blocked", "review")
	st := f.row(t, "build")
	if st.State != "review" || st.SHA == nil || *st.SHA != tipSHA {
		t.Fatal("stale green overwrote changed patch")
	}
	events, err := f.s.History(ctx, f.p)
	must(t, err)
	for _, e := range events {
		if e.Action == "green" {
			t.Fatal("stale green event")
		}
	}
}

func TestHeadChangedDuringDownload(t *testing.T) {
	f := setup(t)
	f.review(t)
	f.expect(t, "build", "advanced", "ci")
	f.c = coordinator.NewWithTransport(route{server: f.g.server.URL, received: func(r *http.Request, resp *http.Response) {
		if strings.HasSuffix(r.URL.Path, "/zip") {
			f.g.edit(func(g *github) { g.pr["head"].(doc)["sha"] = tipSHA })
		}
	}})
	f.expect(t, "build", "blocked", "ci")
	f.g.edit(func(g *github) {
		if g.adds != 0 {
			t.Fatal("labeled changed head")
		}
	})
}
