package dashboard

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/frostyard/org-work/internal/ledger"
)

func testLedger(t *testing.T, fixture string) (string, *ledger.Store) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "work #?.sqlite")
	s, err := ledger.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if fixture != "" {
		b, err := os.ReadFile(fixture)
		if err != nil {
			t.Fatal(err)
		}
		u := url.URL{Scheme: "file", Path: path}
		writer, err := sql.Open("sqlite", u.String())
		if err != nil {
			t.Fatal(err)
		}
		defer writer.Close()
		if _, err := writer.Exec(string(b)); err != nil {
			t.Fatal(err)
		}
	}
	return path, s
}

func testDashboard(t *testing.T, path string) *dashboard {
	t.Helper()
	s, err := ledger.OpenExistingReader(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	d, err := newDashboard(t.Context(), s.DashboardSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func requireText(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, s := range want {
		if !strings.Contains(got, s) {
			t.Errorf("response lacks %q", s)
		}
	}
}

const demo = "../../examples/dashboard-demo.sql"

func TestInitialSnapshotAndEscaping(t *testing.T) {
	path, writer := testLedger(t, demo)
	if _, err := writer.Propose(t.Context(), `operator <new>`, `A <tag data-init="marker"> & text`, `javascript:invalid`); err != nil {
		t.Fatal(err)
	}
	d := testDashboard(t, path)
	w := httptest.NewRecorder()
	d.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "http://lan-host.local/", nil))
	if w.Code != http.StatusOK || !strings.Contains(w.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unexpected response: %v", w.Result().Status)
	}
	html := w.Body.String()
	requireText(t, html, "Customer report delivery", "Quarterly handoff checklist", "Needs approval", "Checks passed", "Ready for human merge",
		"Satisfied", "Outstanding", `href="#`+stepID(1, "data-contract")+`"`, `href="#`+stepID(1, "sample-export")+`"`, "No prerequisites", "Capacity limits", "Repository branch limit",
		"No steps recorded", "No worker selected", "Not recorded for this claim", "Actual claimant", "builder-river", "demo/workbench", "Required · an orchestrator", "Documentation checks passed",
		`href="https://example.org/plans/report/v2"`, `href="https://github.com/demo/report-docs/pull/12"`, "2026 · 14:30:00 UTC", `data-preserve-attr="open"`, `data-init="@get('/events'`,
		`A &lt;tag data-init=&#34;marker&#34;&gt; &amp; text`, `operator &lt;new&gt;`, `javascript:invalid`)
	for _, raw := range []string{`<tag data-init="marker">`, `href="javascript:invalid"`, `href="#ZgotmplZ"`} {
		if strings.Contains(html, raw) {
			t.Errorf("unexpected unescaped or invalid markup %q", raw)
		}
	}
}

func TestAnonymousReadOnlySurface(t *testing.T) {
	path, _ := testLedger(t, "")
	d := testDashboard(t, path)
	for _, row := range []struct {
		method, path string
		status       int
	}{
		{"GET", "/", 200}, {"HEAD", "/", 200}, {"POST", "/", 405}, {"DELETE", "/", 405},
		{"POST", "/events", 405}, {"HEAD", "/events", 405}, {"OPTIONS", "/events", 405},
		{"GET", "/assets/dashboard.css", 200}, {"GET", "/assets/datastar-v1.0.5.js", 200}, {"GET", "/assets/datastar-LICENSE.md", 200},
		{"GET", "/assets/../dashboard.html", 404}, {"GET", "/assets/%2e%2e/dashboard.html", 404}, {"GET", "/db", 404}, {"POST", "/approve", 404},
	} {
		w := httptest.NewRecorder()
		d.ServeHTTP(w, httptest.NewRequest(row.method, "http://any-host:1234"+row.path, nil))
		if w.Code != row.status {
			t.Errorf("%s %s: got %d, want %d", row.method, row.path, w.Code, row.status)
		}
		if row.method == "HEAD" && row.status == 200 && w.Body.Len() != 0 {
			t.Errorf("HEAD returned a body")
		}
		if row.method == "GET" && row.path == "/" {
			requireText(t, w.Body.String(), "No plans yet", "No activity recorded", "Optional · unselected")
		}
		if row.path == "/assets/datastar-v1.0.5.js" {
			if want := "7380e0344b7f937d80ad70ededa1c28578173157ee4748be1850991491d911fd"; fmt.Sprintf("%x", sha256.Sum256(w.Body.Bytes())) != want {
				t.Error("served Datastar does not match upstream bundle")
			}
		}
	}
}

func TestStreamRefreshReconnectAndCancellation(t *testing.T) {
	path, writer := testLedger(t, "")
	d := testDashboard(t, path)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	pollDone := make(chan struct{})
	go func() { defer close(pollDone); d.poll(ctx, 15*time.Millisecond) }()
	defer func() { stop(); <-pollDone }()
	released := make(chan struct{}, 2)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		d.ServeHTTP(w, r)
		released <- struct{}{}
	}))
	defer s.Close()
	connect := func() (*bufio.Reader, func()) {
		t.Helper()
		streamCtx, cancel := context.WithCancel(ctx)
		req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, s.URL+"/events", nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		res, err := s.Client().Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "text/event-stream" {
			t.Errorf("SSE response: %v", res.Status)
		}
		return bufio.NewReader(res.Body), func() { cancel(); res.Body.Close() }
	}
	r, closeFirst := connect()
	defer closeFirst()
	requireText(t, readSSE(t, r), "event: datastar-patch-elements", `data: elements <main id="work"`, "No plans yet")
	requireText(t, readSSE(t, r), `event: datastar-patch-signals`, `{"feed":"Live"}`)
	id, err := writer.Propose(ctx, "operator", "New proposal 🚀", "line 1\revent: forged\r\nline 2")
	if err != nil {
		t.Fatal(err)
	}
	patch := readSSE(t, r)
	requireText(t, patch, "New proposal 🚀", "Proposed", "\ndata: elements event: forged\n")
	if strings.Contains(patch, "\nevent: forged") {
		t.Fatal("ledger content broke SSE framing")
	}
	if err := writer.AcceptBatch(ctx, []int64{id}); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "Needs approval", "Plan accepted")
	if err := writer.SetLimits(ctx, 7, 8, 9); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "<dt>Active work slots</dt><dd>7</dd>")
	if err := writer.RequireAssignments(ctx); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "Required · an orchestrator")
	manifest := []byte(`[{"key":"ship","repo":"demo/report","brief":"Build the report","done":"Report delivered","deps":[]}]`)
	if err := writer.ApproveBatch(ctx, []ledger.Approval{{Plan: id, Revision: "https://github.com/demo/plans/blob/0123456789abcdef0123456789abcdef01234567/roadmap.md", Manifest: manifest}}); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "Waiting for orchestrator selection")
	if err := writer.Assign(ctx, id, "ship", "dispatch", "selected-worker", "demo", "demo/model", "Fit for this work", false); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "selected-worker", "Worker selected", "Not claimed yet")
	events, err := writer.History(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Pause(ctx, id, "ship", events[len(events)-1].ID, "queued", "", "Worker unavailable"); err != nil {
		t.Fatal(err)
	}
	paused := readSSE(t, r)
	requireText(t, paused, "Step paused", "Pause reason</dt><dd>Worker unavailable", "No worker reserved", "Blocked steps</dt><dd>1")
	if strings.Contains(paused, "Other blockers") {
		t.Fatal("pause repeated as a separate blocker")
	}
	closeFirst()
	select {
	case <-released:
	case <-ctx.Done():
		t.Fatal("disconnected subscriber did not exit")
	}

	r, closeSecond := connect()
	defer closeSecond()
	requireText(t, readSSE(t, r), "New proposal 🚀", "selected-worker", "<dt>Active work slots</dt><dd>7</dd>", "Paused phase")
	requireText(t, readSSE(t, r), `{"feed":"Live"}`)
	events, err = writer.History(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.Unpause(ctx, id, "ship", events[len(events)-1].ID, "Worker available"); err != nil {
		t.Fatal(err)
	}
	requireText(t, readSSE(t, r), "Step unpaused", "Queued steps</dt><dd>1", "Blocked steps</dt><dd>0", "selected-worker")
}

func TestRefreshKeepsLastGoodSnapshotAndSignalsRecovery(t *testing.T) {
	var unavailable bool
	d, err := newDashboard(t.Context(), func(context.Context) (ledger.DashboardSnapshot, error) {
		if unavailable {
			return ledger.DashboardSnapshot{}, errors.New("temporarily unavailable")
		}
		return ledger.DashboardSnapshot{Board: ledger.Board{Plans: []ledger.Plan{{ID: 1, Title: "Keep this plan"}}}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	good, changed := d.latest()
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changed:
		t.Fatal("identical refresh published a patch")
	default:
	}
	unavailable = true
	if err := d.refresh(t.Context()); err == nil {
		t.Fatal("read failure lost")
	}
	stale, recovered := d.latest()
	if stale.ok || stale.html != good.html {
		t.Fatal("stale snapshot should keep last good content")
	}
	select {
	case <-changed:
	default:
		t.Fatal("stale state not published")
	}
	unavailable = false
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-recovered:
	default:
		t.Fatal("health recovery not published")
	}
	if current, _ := d.latest(); !current.ok || current.html != good.html {
		t.Fatal("recovered snapshot not marked healthy")
	}
}

func readSSE(t *testing.T, r *bufio.Reader) string {
	t.Helper()
	var b strings.Builder
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\n" {
			return b.String()
		}
		b.WriteString(line)
	}
}

func TestReaderDoesNotCreateOrMigrate(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.sqlite")
	empty := filepath.Join(dir, "empty.sqlite")
	if err := os.WriteFile(empty, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{missing, empty, ":memory:", dir} {
		if err := Serve(t.Context(), path, "127.0.0.1:0", io.Discard); err == nil {
			t.Fatalf("started with %q", path)
		}
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("missing DB created or stat failed: %v", err)
	}
	if info, err := os.Stat(empty); err != nil || info.Size() != 0 {
		t.Fatalf("zero-byte DB changed: %v", err)
	}
	path := filepath.Join(dir, "historical.sqlite")
	data, err := os.ReadFile("../../acceptance/testdata/pre-assignment.sql")
	if err != nil {
		t.Fatal(err)
	}
	writer, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Exec(string(data)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0444); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	d := testDashboard(t, path)
	w := httptest.NewRecorder()
	d.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	requireText(t, w.Body.String(), "Not recorded · historical ledger", "No worker selected", "acme/lib")
	if after, err := os.ReadFile(path); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("historical ledger changed: %v", err)
	}
	s, err := ledger.OpenExistingReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err := s.SetLimits(t.Context(), 8, 9, 10); err == nil {
		t.Fatal("read-only reader accepted a mutation")
	}
}

func TestServeLogsBoundAddressAndStopsWithOpenStream(t *testing.T) {
	path, _ := testLedger(t, "")
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	r, w := io.Pipe()
	defer r.Close()
	done := make(chan error, 1)
	go func() { err := Serve(ctx, path, "127.0.0.1:0", w); w.CloseWithError(err); done <- err }()
	line, err := bufio.NewReader(r).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	requireText(t, line, "dashboard listening on 127.0.0.1:", "(read-only)")
	addr := strings.Fields(line)[4]
	if addr == "127.0.0.1:0" {
		t.Fatal("logged configured rather than actual port")
	}
	requestCtx, cancelRequest := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancelRequest()
	req, err := http.NewRequestWithContext(requestCtx, "GET", "http://"+addr+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop with an open stream")
	}
}
