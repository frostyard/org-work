package coordinator_test

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// An HTTP service, not a mock of the coordinator interface. It owns PRs,
// labels, workflow evidence, and file contents independently of the ledger and
// test client processes. No response structs or fixtures come from production.
type doc = map[string]any

const (
	headSHA      = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mergeSHA     = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	tipSHA       = "cccccccccccccccccccccccccccccccccccccccc"
	repo         = "acme/library"
	branch       = "topic/v2"
	prURL        = "https://github.com/Acme/Library/pull/7"
	path         = "docs/v2.txt"
	contract     = "v2 Ω\n"
	label        = "Ready for human"
	approvedDone = "ship v2"
)

var brief = strings.Repeat("界", 242)

type github struct {
	mu                                       sync.Mutex
	server                                   *httptest.Server
	pr                                       doc
	exists, skipLabel, fullPages, redirect   bool
	originLeak                               bool
	prs                                      []doc
	headTip, baseTip, defaultBranch, compare string
	checks, runs, arts                       []doc
	archive                                  []byte
	files                                    map[string]doc
	failRequest                              string
	afterLabel                               func()
	creates, adds, requests, downloads       int
	reads                                    map[string]int
}

func newGithub(t *testing.T) *github {
	t.Helper()
	g := &github{headTip: headSHA, baseTip: tipSHA, defaultBranch: "main", compare: "ahead", reads: map[string]int{}}
	g.pr = doc{"number": 7, "html_url": prURL, "state": "open", "merged": false, "head": doc{"ref": branch, "repo": doc{"full_name": "Acme/Library"}, "sha": headSHA}, "base": doc{"ref": "main", "repo": doc{"full_name": "Acme/Library"}}, "labels": []doc{}}
	g.checks = []doc{{"id": 51, "check_suite": doc{"id": 42}, "name": "contract CI", "status": "completed", "conclusion": "success", "head_sha": headSHA, "app": doc{"slug": "github-actions"}}}
	g.runs = []doc{{"id": 73, "check_suite_id": 42, "head_sha": headSHA, "event": "pull_request", "head_branch": branch, "head_repository": doc{"full_name": "Acme/Library"}, "pull_requests": []doc{{"number": 7}}, "status": "completed", "conclusion": "failure", "run_attempt": 2, "run_started_at": "2026-12-09T20:03:01Z"}}
	g.arts = []doc{{"id": 61, "name": "proof", "expired": false, "size_in_bytes": 203, "created_at": "2026-12-09T21:03:01+01:00"}}
	g.archive = makeZIP(t, [2]string{"notes", "other"}, [2]string{path, contract})
	g.files = map[string]doc{}
	for _, s := range []string{mergeSHA, tipSHA} {
		g.files[s] = doc{"type": "file", "encoding": "base64", "content": base64.StdEncoding.EncodeToString([]byte(contract))}
	}
	g.server = httptest.NewServer(g)
	t.Cleanup(g.server.Close)
	return g
}
func makeZIP(t *testing.T, entries ...[2]string) []byte {
	t.Helper()
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for _, e := range entries {
		f, err := w.Create(e[0])
		if err != nil {
			t.Fatal(err)
		}
		if _, err = f.Write([]byte(e[1])); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
func (g *github) edit(fn func(*github)) { g.mu.Lock(); defer g.mu.Unlock(); fn(g) }
func (g *github) merge() {
	g.pr["state"] = "closed"
	g.pr["merged"] = true
	g.pr["merged_by"] = doc{"login": "human", "type": "User"}
	g.pr["merge_commit_sha"] = mergeSHA
}
func (g *github) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.requests++
	if r.URL.Path == "/signed.zip" {
		g.originLeak = r.Header.Get("Authorization") != ""
		w.Write(g.archive)
		return
	}
	if r.Header.Get("Authorization") != "Bearer dummy-test-token" {
		http.Error(w, "token required", 401)
		return
	}
	prefix := "/repos/" + repo
	if r.URL.Path != prefix && !strings.HasPrefix(r.URL.Path, prefix+"/") {
		http.NotFound(w, r)
		return
	}
	p := strings.TrimPrefix(r.URL.Path, prefix)
	call := r.Method + " " + p
	g.reads[call]++
	if call == g.failRequest {
		http.Error(w, "transient failure", 503)
		return
	}
	q := r.URL.Query()
	reply := func(v any) { w.Header().Set("Content-Type", "application/json"); json.NewEncoder(w).Encode(v) }
	page := func(key string, items []doc) {
		n, err := strconv.Atoi(q.Get("page"))
		if q.Get("per_page") != "100" || err != nil || n < 1 {
			http.Error(w, "bad page", 400)
			return
		}
		start := min(len(items), (n-1)*100)
		end := min(start+100, len(items))
		out := append([]doc{}, items[start:end]...)
		if key == "" {
			reply(out)
		} else {
			reply(doc{key: out, "total_count": len(items)})
		}
	}
	switch call {
	case "GET /pulls":
		if q.Get("state") != "all" || q.Get("head") != "acme:"+branch {
			http.Error(w, "wrong PR search", 400)
			return
		}
		if g.fullPages {
			reply(make([]doc, 100))
			return
		}
		if g.prs != nil {
			page("", g.prs)
		} else if g.exists {
			page("", []doc{g.pr})
		} else {
			page("", nil)
		}
	case "POST /pulls":
		var payload map[string]string
		if json.NewDecoder(r.Body).Decode(&payload) != nil || !reflect.DeepEqual(payload, map[string]string{"head": branch, "base": "main", "title": strings.Repeat("界", 240), "body": approvedDone}) {
			http.Error(w, "unapproved PR", 422)
			return
		}
		g.creates++
		if g.exists {
			http.Error(w, "already exists", 422)
			return
		}
		g.exists = true
		reply(g.pr)
	case "GET /pulls/7":
		if !g.exists {
			http.NotFound(w, r)
			return
		}
		reply(g.pr)
	case "GET /branches/" + branch:
		reply(doc{"commit": doc{"sha": g.headTip}})
	case "GET /branches/main":
		reply(doc{"commit": doc{"sha": g.baseTip}})
	case "GET /commits/" + headSHA + "/check-runs":
		if q.Get("check_name") != "contract CI" || q.Get("filter") != "latest" {
			http.Error(w, "wrong check query", 400)
			return
		}
		page("check_runs", g.checks)
	case "GET /actions/runs":
		if q.Get("head_sha") != headSHA || q.Get("event") != "pull_request" || q.Get("check_suite_id") != "42" {
			http.Error(w, "wrong run query", 400)
			return
		}
		page("workflow_runs", g.runs)
	case "GET /actions/runs/73/artifacts":
		page("artifacts", g.arts)
	case "GET /actions/artifacts/61/zip":
		g.downloads++
		if g.redirect {
			http.Redirect(w, r, "https://test.blob.core.windows.net/signed.zip", 302)
		} else {
			w.Write(g.archive)
		}
	case "POST /issues/7/labels":
		var payload map[string][]string
		if json.NewDecoder(r.Body).Decode(&payload) != nil || !reflect.DeepEqual(payload, map[string][]string{"labels": {label}}) {
			http.Error(w, "unapproved labels", 422)
			return
		}
		g.adds++
		if !g.skipLabel {
			g.pr["labels"] = []doc{{"name": label}}
		}
		if g.afterLabel != nil {
			g.afterLabel()
		}
		reply(g.pr["labels"])
	case "GET ":
		reply(doc{"default_branch": g.defaultBranch})
	case "GET /compare/" + mergeSHA + "..." + tipSHA:
		reply(doc{"status": g.compare})
	case "GET /contents/" + path:
		file, ok := g.files[q.Get("ref")]
		if !ok {
			http.NotFound(w, r)
			return
		}
		reply(file)
	default:
		http.NotFound(w, r)
	}
}

// Route exactly the two expected origins to localhost. Never fall through to
// the network, even when a test submits an unexpected URL.
type route struct {
	server   string
	received func(*http.Request, *http.Response)
}

func (rt route) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || (r.URL.Host != "api.github.com" && r.URL.Host != "test.blob.core.windows.net") {
		return nil, fmt.Errorf("unexpected origin: %s", r.URL.Host)
	}
	u, err := url.Parse(rt.server)
	if err != nil {
		return nil, err
	}
	req := r.Clone(r.Context())
	req.URL.Scheme = u.Scheme
	req.URL.Host = u.Host
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err == nil && rt.received != nil {
		rt.received(r, resp)
	}
	return resp, err
}
