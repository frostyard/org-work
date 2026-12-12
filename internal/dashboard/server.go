// Package dashboard serves a read-only projection of the org-work ledger.
package dashboard

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/frostyard/org-work/internal/ledger"
)

const DefaultAddr = "0.0.0.0:8080"

//go:embed dashboard.html assets/*
var files embed.FS

var pages = template.Must(template.New("dashboard.html").Funcs(template.FuncMap{
	"webURL": webURL, "planID": planID, "stepID": stepID,
}).ParseFS(files, "dashboard.html"))

// One poller per server, not per client. Slow clients drop intermediate
// revisions; every patch contains the complete current projection.
type dashboard struct {
	read    func(context.Context) (ledger.DashboardSnapshot, error)
	mu      sync.Mutex
	current snapshot
	changed chan struct{}
}

type snapshot struct {
	view boardView
	html string
	ok   bool
}

func newDashboard(ctx context.Context, read func(context.Context) (ledger.DashboardSnapshot, error)) (*dashboard, error) {
	d := &dashboard{read: read, changed: make(chan struct{})}
	if err := d.refresh(ctx); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *dashboard) latest() (snapshot, <-chan struct{}) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.current, d.changed
}

func (d *dashboard) refresh(ctx context.Context) error {
	snap, err := d.read(ctx)
	var next snapshot
	if err == nil {
		next.view = project(snap)
		var html bytes.Buffer
		err = pages.ExecuteTemplate(&html, "work", next.view)
		next.html = html.String()
		next.ok = err == nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		// Keep the last good board visible and mark it as stale.
		next = d.current
		next.ok = false
	}
	if next.ok != d.current.ok || next.html != d.current.html {
		d.current = next
		close(d.changed)
		d.changed = make(chan struct{})
	}
	return err
}

func (d *dashboard) poll(ctx context.Context, every time.Duration) {
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			_ = d.refresh(ctx)
		}
	}
}

func (d *dashboard) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	// Datastar compiles expressions with Function. All expressions in the
	// template are constants; ledger content never enters a data-* expression.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' 'unsafe-eval'; style-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "no-store")
	path := r.URL.EscapedPath()
	var asset, contentType string
	switch path {
	case "/", "/events":
	case "/assets/dashboard.css":
		asset, contentType = "assets/dashboard.css", "text/css; charset=utf-8"
	case "/assets/datastar-v1.0.5.js":
		asset, contentType = "assets/datastar-v1.0.5.js", "text/javascript; charset=utf-8"
	case "/assets/datastar-LICENSE.md":
		asset, contentType = "assets/datastar-LICENSE.md", "text/plain; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet && (r.Method != http.MethodHead || path == "/events") {
		allow := "GET, HEAD"
		if path == "/events" {
			allow = "GET"
		}
		w.Header().Set("Allow", allow)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if asset != "" {
		body, err := files.ReadFile(asset)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", contentType)
		if r.Method == http.MethodGet {
			_, _ = w.Write(body)
		}
		return
	}
	if path == "/events" {
		d.stream(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method == http.MethodHead {
		return
	}
	s, _ := d.latest()
	var page bytes.Buffer
	if err := pages.Execute(&page, s.view); err != nil {
		http.Error(w, "Dashboard unavailable", http.StatusInternalServerError)
		return
	}
	_, _ = page.WriteTo(w)
}

func (d *dashboard) stream(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	ctrl := http.NewResponseController(w)
	send := func(content string) error {
		// A client that stops reading must not hold an HTTP handler indefinitely.
		if err := ctrl.SetWriteDeadline(time.Now().Add(5 * time.Second)); err != nil && !errors.Is(err, http.ErrNotSupported) {
			return err
		}
		defer ctrl.SetWriteDeadline(time.Time{})
		if _, err := io.WriteString(w, content); err != nil {
			return err
		}
		return ctrl.Flush()
	}
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	var last snapshot
	for first := true; ; first = false {
		current, changed := d.latest()
		var patch strings.Builder
		if first || current.html != last.html {
			patch.WriteString("event: datastar-patch-elements\n")
			// Prefix every line, including lines originating in ledger text.
			for _, line := range strings.Split(normalizeLines(current.html), "\n") {
				fmt.Fprintf(&patch, "data: elements %s\n", line)
			}
			patch.WriteByte('\n')
		}
		if first || current.ok != last.ok {
			state := "Live"
			if !current.ok {
				state = "Ledger unavailable · showing last snapshot"
			}
			fmt.Fprintf(&patch, "event: datastar-patch-signals\ndata: signals {\"feed\":%q}\n\n", state)
		}
		if patch.Len() != 0 && send(patch.String()) != nil {
			return
		}
		last = current
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-ping.C:
			if send(": keepalive\n\n") != nil {
				return
			}
		}
	}
}

func normalizeLines(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n")
}

// Serve validates the existing ledger before binding. Cancelling ctx closes
// the stream handlers and stops the poller before the ledger is closed.
func Serve(ctx context.Context, path, addr string, out io.Writer) error {
	store, err := ledger.OpenExistingReader(path)
	if err != nil {
		return err
	}
	defer store.Close()
	d, err := newDashboard(ctx, store.DashboardSnapshot)
	if err != nil {
		return fmt.Errorf("read existing ledger: %w", err)
	}
	listener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if _, err := fmt.Fprintf(out, "org-work dashboard listening on %s (read-only)\n", listener.Addr()); err != nil {
		return err
	}
	running, stop := context.WithCancel(ctx)
	defer stop()
	server := &http.Server{
		Handler:           d,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return running },
	}
	pollDone := make(chan struct{})
	go func() {
		defer close(pollDone)
		d.poll(running, time.Second)
	}()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	select {
	case err = <-served:
		stop()
	case <-running.Done():
		deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = server.Shutdown(deadline)
		cancel()
		if err != nil {
			_ = server.Close()
		}
		<-served
	}
	<-pollDone
	return err
}
