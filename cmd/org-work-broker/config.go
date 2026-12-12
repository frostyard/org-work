//go:build unix

package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
)

type config struct {
	Binary    string     `json:"binary"`
	Database  string     `json:"database"`
	Endpoints []endpoint `json:"endpoints"`
}

type endpoint struct {
	Socket   string `json:"socket"`
	Role     string `json:"role"`
	Actor    string `json:"actor"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Roster   string `json:"roster,omitempty"`
}

// Never canonicalize untrusted input through symlinks. Every existing directory
// must be controlled by the operator or root. A root-owned sticky /tmp is OK
// as an ancestor, never as the private immediate parent of a mutable path.
func safeParent(path string, private bool) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || path == "/" || strings.ContainsRune(path, 0) {
		return fmt.Errorf("expected a clean absolute file path: %q", path)
	}
	parent := filepath.Dir(path)
	for dir := parent; ; dir = filepath.Dir(dir) {
		fi, err := os.Lstat(dir)
		if err != nil {
			return err
		}
		uid := fi.Sys().(*syscall.Stat_t).Uid
		own := uid == uint32(os.Geteuid())
		stickyRoot := uid == 0 && fi.Mode()&os.ModeSticky != 0
		if !fi.IsDir() || (!own && uid != 0) || (fi.Mode().Perm()&0022 != 0 && !stickyRoot) || (private && dir == parent && (!own || fi.Mode().Perm()&0077 != 0)) {
			return fmt.Errorf("unsafe directory: %s", dir)
		}
		if dir == "/" {
			break
		}
	}
	return nil
}

func safeFile(path string, binary bool) error {
	if err := safeParent(path, !binary); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	uid := fi.Sys().(*syscall.Stat_t).Uid
	if !fi.Mode().IsRegular() || fi.Mode()&(os.ModeSetuid|os.ModeSetgid) != 0 || fi.Mode().Perm()&0022 != 0 || (uid != uint32(os.Geteuid()) && !(binary && uid == 0)) {
		return fmt.Errorf("unsafe file: %s", path)
	}
	if binary && fi.Mode().Perm()&0111 == 0 {
		return fmt.Errorf("not executable: %s", path)
	}
	if !binary && fi.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("file must be owner-private: %s", path)
	}
	return nil
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)
var modelPartRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:+@-]*$`)

func (e endpoint) validate() error {
	switch e.Role {
	case "coder", "reviewer":
		if e.Roster != "" {
			return errors.New("roster only allowed on orchestrator")
		}
	case "orchestrator":
		if err := safeFile(e.Roster, false); err != nil {
			return fmt.Errorf("roster: %w", err)
		}
	default:
		return fmt.Errorf("unauthorized role %q", e.Role)
	}
	if !nameRE.MatchString(e.Actor) || !nameRE.MatchString(e.Provider) {
		return errors.New("invalid actor or provider name")
	}
	model, ok := strings.CutPrefix(e.Model, e.Provider+"/")
	if !ok || len(e.Model) > 512 {
		return errors.New("model must be provider-qualified")
	}
	for _, part := range strings.Split(model, "/") {
		if !modelPartRE.MatchString(part) {
			return errors.New("invalid model name")
		}
	}
	return safeParent(e.Socket, true)
}

func readConfig(path string) (config, error) {
	var cfg config
	if err := safeFile(path, false); err != nil {
		return cfg, err
	}
	f, err := os.Open(path)
	if err != nil {
		return cfg, err
	}
	defer f.Close()
	const cap = 64 << 10
	r := &io.LimitedReader{R: f, N: cap + 1}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err = dec.Decode(&cfg); err != nil {
		return cfg, err
	}
	if err = dec.Decode(new(any)); err != io.EOF || r.N == 0 {
		return cfg, errors.New("trailing or oversized configuration")
	}
	if err := safeFile(cfg.Binary, true); err != nil {
		return cfg, fmt.Errorf("binary: %w", err)
	}
	if err := safeFile(cfg.Database, false); err != nil {
		return cfg, fmt.Errorf("database: %w", err)
	}
	// SQLite may open existing sidecars itself, outside our path checks.
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if err := safeFile(cfg.Database+suffix, false); err != nil && !os.IsNotExist(err) {
			return cfg, err
		}
	}
	if len(cfg.Endpoints) == 0 || len(cfg.Endpoints) > 32 {
		return cfg, errors.New("expected 1..32 endpoints")
	}
	seen := map[string]bool{}
	for _, e := range cfg.Endpoints {
		if err := e.validate(); err != nil {
			return cfg, err
		}
		if seen[e.Socket] {
			return cfg, fmt.Errorf("duplicate socket %s", e.Socket)
		}
		seen[e.Socket] = true
	}
	return cfg, nil
}

func (e endpoint) args(db string) []string {
	args := []string{"--db", db, "mcp", "--role", e.Role, "--actor", e.Actor, "--provider", e.Provider, "--model", e.Model}
	if e.Role == "orchestrator" {
		args = append(args, "--roster", e.Roster)
	}
	return args
}
