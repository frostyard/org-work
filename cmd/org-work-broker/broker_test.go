//go:build unix

package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

type hello struct {
	Args   []string
	PID    int
	Secret string
	CWD    string
}

// The real server execs a private copy of this binary. No ledger, network
// service, shell command, PATH lookup, or actual provider is required.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "serve", "connect":
			main()
			return
		case "--db":
			if os.Args[7] == "hang" {
				signal.Ignore(syscall.SIGTERM)
			}
			cwd, _ := os.Getwd()
			json.NewEncoder(os.Stdout).Encode(hello{os.Args[1:], os.Getpid(), os.Getenv("BROKER_TEST_SECRET"), cwd})
			fmt.Fprintln(os.Stderr, "private backend diagnostics")
			switch os.Args[7] { // actor
			case "hang":
				time.Sleep(time.Hour)
			case "bye":
				return
			}
			io.Copy(os.Stdout, os.Stdin)
			fmt.Fprint(os.Stdout, "<EOF>")
			return
		}
	}
	os.Exit(m.Run())
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
func file(t *testing.T, p string, data []byte, mode os.FileMode) {
	t.Helper()
	must(t, os.WriteFile(p, data, mode))
}
func fixture(t *testing.T) (string, config) {
	t.Helper()
	tmp, err := filepath.EvalSymlinks("/tmp")
	must(t, err)
	d, err := os.MkdirTemp(tmp, "owb-")
	must(t, err)
	t.Cleanup(func() { os.RemoveAll(d) })
	exe, err := os.Executable()
	must(t, err)
	bin := filepath.Join(d, "backend")
	in, err := os.Open(exe)
	must(t, err)
	defer in.Close()
	out, err := os.OpenFile(bin, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	must(t, err)
	_, err = io.Copy(out, in)
	must(t, err)
	must(t, out.Close())
	db := filepath.Join(d, "db")
	file(t, db, nil, 0600)
	roster := filepath.Join(d, "roster")
	file(t, roster, []byte("{}"), 0600)
	cfg := config{Binary: bin, Database: db}
	for _, role := range []string{"coder", "reviewer", "orchestrator"} {
		e := endpoint{Socket: filepath.Join(d, role), Role: role, Actor: role + "-one", Provider: "org", Model: "org/example"}
		if role == "orchestrator" {
			e.Roster = roster
		}
		cfg.Endpoints = append(cfg.Endpoints, e)
	}
	return d, cfg
}
func conf(t *testing.T, d string, c config) string {
	t.Helper()
	b, err := json.Marshal(c)
	must(t, err)
	p := filepath.Join(d, "config")
	file(t, p, b, 0600)
	return p
}

func TestValidation(t *testing.T) {
	d, base := fixture(t)
	for _, role := range []string{"owner", "operator", "observer", "coordinator", "mcp", "", "Coder"} {
		e := base.Endpoints[0]
		e.Role = role
		if err := e.validate(); err == nil {
			t.Errorf("allowed role %q", role)
		}
	}
	for label, change := range map[string]func(*config){
		"unexpected roster": func(c *config) { c.Endpoints[0].Roster = base.Database },
		"missing roster":    func(c *config) { c.Endpoints[2].Roster = "" },
		"model mismatch":    func(c *config) { c.Endpoints[0].Model = "else/example" },
		"missing actor":     func(c *config) { c.Endpoints[0].Actor = "" },
		"relative path":     func(c *config) { c.Database = "db" },
		"socket traversal":  func(c *config) { c.Endpoints[0].Socket = d + "/../sock" },
		"duplicate":         func(c *config) { c.Endpoints[1].Socket = c.Endpoints[0].Socket },
	} {
		t.Run(label, func(t *testing.T) {
			c := base
			c.Endpoints = append([]endpoint(nil), base.Endpoints...)
			change(&c)
			if _, err := readConfig(conf(t, d, c)); err == nil {
				t.Fatal("accepted")
			}
		})
	}
	p := conf(t, d, base)
	_, err := readConfig(p)
	must(t, err)
	for _, leaf := range []string{base.Binary, base.Database, base.Endpoints[2].Roster, p} {
		must(t, os.Rename(leaf, leaf+".real"))
		must(t, os.Symlink(leaf+".real", leaf))
		if _, err := readConfig(p); err == nil {
			t.Errorf("accepted symlink %s", leaf)
		}
		must(t, os.Remove(leaf))
		must(t, os.Rename(leaf+".real", leaf))
	}
	must(t, os.Symlink(base.Database, base.Database+"-wal"))
	if _, err := readConfig(p); err == nil {
		t.Fatal("accepted symlink sidecar")
	}
	must(t, os.Remove(base.Database+"-wal"))
	must(t, os.Symlink(d, d+"/link"))
	if err := safeParent(d+"/link/sock", true); err == nil {
		t.Fatal("accepted symlink dir")
	}
	must(t, os.Chmod(p, 0644))
	if _, err := readConfig(p); err == nil {
		t.Fatal("accepted exposed config")
	}
	must(t, os.Chmod(p, 0600))
	must(t, os.Chmod(d, 0770))
	if _, err := readConfig(p); err == nil {
		t.Fatal("accepted writable parent")
	}
}

func TestExistingNodesAndRollback(t *testing.T) {
	d, c := fixture(t)
	target := c.Endpoints[1].Socket
	for _, kind := range []string{"file", "symlink", "live", "stale"} {
		t.Run(kind, func(t *testing.T) {
			switch kind {
			case "file":
				file(t, target, []byte("mine"), 0600)
			case "symlink":
				must(t, os.Symlink(c.Database, target))
			default:
				ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: target, Net: "unix"})
				must(t, err)
				ln.SetUnlinkOnClose(false)
				if kind == "stale" {
					must(t, ln.Close())
				} else {
					defer ln.Close()
				}
			}
			fi, err := os.Lstat(target)
			must(t, err)
			defer os.Remove(target)
			if err := serve(context.Background(), c); err == nil {
				t.Fatal("unexpected bind")
			}
			after, err := os.Lstat(target)
			must(t, err)
			if !os.SameFile(fi, after) {
				t.Fatal("replaced pre-existing node")
			}
			if _, err := os.Lstat(c.Endpoints[0].Socket); !os.IsNotExist(err) {
				t.Fatal("partial startup not rolled back")
			}
		})
	}
	l, err := bind(c.Endpoints[0])
	must(t, err)
	must(t, os.Rename(l.Socket, filepath.Join(d, "renamed")))
	file(t, l.Socket, []byte("replacement"), 0600)
	l.close()
	b, err := os.ReadFile(l.Socket)
	must(t, err)
	if string(b) != "replacement" {
		t.Fatal("removed replacement")
	}
}

func start(t *testing.T, d string, c config) func() {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	cmd := exec.Command(exe, "serve", "--config", conf(t, d, c))
	cmd.Env = append(os.Environ(), "BROKER_TEST_SECRET=do-not-forward")
	cmd.Stderr = os.Stderr
	must(t, cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			_ = cmd.Process.Signal(syscall.SIGTERM)
			select {
			case err := <-done:
				if err != nil {
					t.Error(err)
				}
			case <-time.After(6 * time.Second):
				cmd.Process.Kill()
				<-done
				t.Error("broker shutdown timed out")
			}
		})
	}
	t.Cleanup(stop)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if fi, err := os.Lstat(c.Endpoints[len(c.Endpoints)-1].Socket); err == nil && fi.Mode().Perm() == 0600 {
			return stop
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("not listening")
	return nil
}

func TestRelay(t *testing.T) {
	d, c := fixture(t)
	stop := start(t, d, c)
	exe, err := os.Executable()
	must(t, err)
	for _, e := range c.Endpoints {
		t.Run(e.Role, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, exe, "connect", "--socket", e.Socket)
			payload := append(bytes.Repeat([]byte("role=operator\x00\r\n"), 10000), []byte("partial\xff")...)
			cmd.Stdin = bytes.NewReader(payload)
			b, err := cmd.Output()
			must(t, err)
			hdr, tail, ok := bytes.Cut(b, []byte("\n"))
			if !ok {
				t.Fatal("no greeting")
			}
			var h hello
			must(t, json.Unmarshal(hdr, &h))
			expected := []string{"--db", c.Database, "mcp", "--role", e.Role, "--actor", e.Actor, "--provider", e.Provider, "--model", e.Model}
			if e.Role == "orchestrator" {
				expected = append(expected, "--roster", e.Roster)
			}
			if !reflect.DeepEqual(h.Args, expected) || h.Secret != "" || h.CWD != "/" {
				t.Fatalf("wrong launch context: %+v", h)
			}
			if !bytes.Equal(tail, append(payload, []byte("<EOF>")...)) {
				t.Fatal("relay corrupted bytes or dropped EOF response")
			}
		})
	}
	stop()
	for _, e := range c.Endpoints {
		if _, err := os.Lstat(e.Socket); !os.IsNotExist(err) {
			t.Fatal("socket left after stop")
		}
	}
}

func dial(t *testing.T, e endpoint) (net.Conn, *bufio.Reader, hello) {
	t.Helper()
	conn, err := net.DialTimeout("unix", e.Socket, 2*time.Second)
	must(t, err)
	t.Cleanup(func() { conn.Close() })
	must(t, conn.SetDeadline(time.Now().Add(10*time.Second)))
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	must(t, err)
	var h hello
	must(t, json.Unmarshal(line, &h))
	return conn, r, h
}

func TestLimitsAndReaping(t *testing.T) {
	d, c := fixture(t)
	c.Endpoints[0].Actor = "hang"
	stop := start(t, d, c)
	var pids []int
	for i := 0; i < 4; i++ {
		_, _, h := dial(t, c.Endpoints[0])
		pids = append(pids, h.PID)
	}
	extra, err := net.Dial("unix", c.Endpoints[0].Socket)
	must(t, err)
	defer extra.Close()
	extra.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := extra.Read(b[:]); err != io.EOF {
		t.Fatalf("overflow connection: %v", err)
	}
	conn, r, h := dial(t, c.Endpoints[1])
	pids = append(pids, h.PID)
	go io.Copy(io.Discard, r)
	_, _ = io.WriteString(conn, strings.Repeat("x", maxLine+1))
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(h.PID, 0) == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if err := syscall.Kill(h.PID, 0); !errors.Is(err, syscall.ESRCH) {
		t.Fatal("oversized frame did not terminate the session")
	}
	stop()
	for _, pid := range pids {
		if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
			t.Errorf("child %d still present (%v)", pid, err)
		}
	}
}

func TestClientExitsWithOpenStdin(t *testing.T) {
	d, c := fixture(t)
	c.Endpoints[0].Actor = "bye"
	start(t, d, c)
	exe, err := os.Executable()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "connect", "--socket", c.Endpoints[0].Socket)
	stdin, err := cmd.StdinPipe()
	must(t, err)
	defer stdin.Close()
	b, err := cmd.Output()
	must(t, err)
	if !bytes.Contains(b, []byte(strconv.Quote("bye"))) {
		t.Fatal("missing greeting")
	}
}
