//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"syscall"
	"time"
)

const maxLine = 1 << 20 // MCP stdio frames are newline-delimited JSON.

// Count, don't decode or re-encode. No frame-sized allocations. Forward even
// partial lines promptly and preserve every byte on an in-limit stream.
func pumpInput(dst io.Writer, src io.Reader) error {
	buf := make([]byte, 32<<10)
	size := 0
	for {
		n, err := src.Read(buf)
		chunk := buf[:n]
		for rest := chunk; len(rest) > 0; {
			i := bytes.IndexByte(rest, '\n')
			if i < 0 {
				size += len(rest)
				rest = nil
			} else {
				size += i
				rest = rest[i+1:]
			}
			if size > maxLine {
				return errors.New("oversized MCP input frame")
			}
			if i >= 0 {
				size = 0
			}
		}
		if n > 0 {
			if _, e := dst.Write(chunk); e != nil {
				return e
			}
		}
		if err != nil {
			return err
		}
	}
}

// Limit a backend that stops consuming input. StdinPipe uses an os.Pipe
// on Unix, which supports write deadlines.
type backendInput struct{ *os.File }

func (w backendInput) Write(p []byte) (int, error) {
	if err := w.SetWriteDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return 0, err
	}
	return w.File.Write(p)
}

type clientOutput struct {
	c      *net.UnixConn
	cancel context.CancelFunc
}

func (w clientOutput) Write(p []byte) (int, error) {
	w.c.SetWriteDeadline(time.Now().Add(30 * time.Second))
	n, err := w.c.Write(p)
	if err != nil {
		w.cancel()
	}
	return n, err
}

func session(parent context.Context, c *net.UnixConn, binary string, args []string) {
	defer c.Close()
	ctx, cancel := context.WithTimeout(parent, 4*time.Hour)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { c.Close() })
	defer stop()
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = "/"
	cmd.Env = []string{} // do not inherit HOME, tokens, proxy config, PATH, etc.
	cmd.Stdout = clientOutput{c, cancel}
	// No worker-facing stderr, inherited descriptors, shell, or executable lookup.
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 2 * time.Second // escalate to Kill if the trusted backend won't stop
	in, err := cmd.StdinPipe()
	if err != nil {
		return
	}
	pipe, ok := in.(*os.File)
	if !ok {
		in.Close()
		return
	}
	if err := cmd.Start(); err != nil {
		in.Close()
		fmt.Fprintln(os.Stderr, "org-work-broker: backend start:", err)
		return
	}
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		err := pumpInput(backendInput{pipe}, c)
		in.Close()
		if err != io.EOF {
			cancel()
			return
		}
		// A vanished peer and an intentional socket half-close are indistinguishable.
		select {
		case <-ctx.Done():
		case <-time.After(15 * time.Second):
			cancel()
		}
	}()
	_ = cmd.Wait() // always reap, even if the listener or worker has disappeared
	cancel()
	c.Close()
	<-inputDone
}
