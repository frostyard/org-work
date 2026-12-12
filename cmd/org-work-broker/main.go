//go:build unix

// Command org-work-broker bridges isolated workers to fixed owner-run MCP identities.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const usage = "usage: org-work-broker serve --config FILE | connect --socket PATH"

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "org-work-broker:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 3 {
		return errors.New(usage)
	}
	switch {
	case args[0] == "serve" && args[1] == "--config":
		// Process-wide: set once, before bind or spawning any child.
		syscall.Umask(0077)
		cfg, err := readConfig(args[2])
		if err != nil {
			return err
		}
		ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
		defer stop()
		return serve(ctx, cfg)
	case args[0] == "connect" && args[1] == "--socket":
		return connect(args[2])
	default:
		return errors.New(usage)
	}
}

type listener struct {
	*net.UnixListener
	endpoint
	file os.FileInfo
}

func bind(e endpoint) (*listener, error) {
	// bind is exclusive. Never "probe then remove" a stale or live entry.
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: e.Socket, Net: "unix"})
	if err != nil {
		return nil, err
	}
	ln.SetUnlinkOnClose(false)
	fi, err := os.Lstat(e.Socket)
	if err != nil || fi.Mode()&os.ModeSocket == 0 {
		ln.Close()
		return nil, fmt.Errorf("cannot identify bound socket: %s", e.Socket)
	}
	l := &listener{ln, e, fi}
	if err := os.Chmod(e.Socket, 0600); err != nil {
		l.close()
		return nil, err
	}
	return l, nil
}

func (l *listener) close() {
	// Do not remove a replacement. The private directory must exclude other
	// writers (including sandboxed workers); POSIX has no unlink-if-same-inode.
	if fi, err := os.Lstat(l.Socket); err == nil && os.SameFile(l.file, fi) {
		_ = os.Remove(l.Socket)
	}
	_ = l.UnixListener.Close()
}

func serve(parent context.Context, cfg config) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var ls []*listener
	for _, e := range cfg.Endpoints {
		l, err := bind(e)
		if err != nil {
			for _, prev := range ls {
				prev.close()
			}
			return err
		}
		ls = append(ls, l)
	}
	var group sync.WaitGroup
	errs := make(chan error, len(ls))
	for _, l := range ls {
		group.Add(1)
		go func() {
			defer group.Done()
			slots := make(chan struct{}, 4) // one noisy role cannot occupy another role's slots
			for {
				c, err := l.AcceptUnix()
				if err != nil {
					errs <- err
					return
				}
				select {
				case slots <- struct{}{}:
					group.Add(1)
					go func() {
						defer group.Done()
						defer func() { <-slots }()
						session(ctx, c, cfg.Binary, l.args(cfg.Database))
					}()
				default:
					c.Close()
				}
			}
		}()
	}
	var err error
	select {
	case <-parent.Done():
	case err = <-errs:
	}
	cancel()
	for _, l := range ls {
		l.close()
	}
	group.Wait()
	return err
}

func connect(path string) error {
	if err := safeParent(path, true); err != nil {
		return err
	}
	fi, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSocket == 0 || fi.Mode().Perm() != 0600 || fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Geteuid()) {
		return errors.New("expected own mode-0600 socket")
	}
	conn, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return err
	}
	c := conn.(*net.UnixConn)
	defer c.Close()
	// Preserve half-close: an MCP server can send final bytes after stdin EOF.
	// This is a one-shot process: remote EOF must exit even if stdin is idle.
	input := make(chan error, 1)
	go func() {
		_, err := io.Copy(c, os.Stdin)
		input <- err
		if err != nil {
			c.Close()
		} else {
			c.CloseWrite()
		}
	}()
	_, err = io.Copy(os.Stdout, c)
	select {
	case inErr := <-input:
		if inErr != nil {
			return inErr
		}
	default:
	}
	return err
}
