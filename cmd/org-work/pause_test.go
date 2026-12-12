package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestPauseUsage(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, &out); err != nil || !strings.Contains(out.String(), pauseUsage) {
		t.Fatalf("missing operator pause help: %v, %s", err, out.String())
	}
	prefix := []string{"--db", filepath.Join(t.TempDir(), "ledger.sqlite")}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"pause", "1", "build", "1", "coding", "-"}, pauseUsage},
		{[]string{"pause", "1", "build", "1", "coding", "-", "stopped", "extra"}, pauseUsage},
		{[]string{"pause", "1", " ", "1", "coding", "-", "stopped"}, pauseUsage},
		{[]string{"pause", "1", "build", "1", " ", "-", "stopped"}, pauseUsage},
		{[]string{"pause", "1", "build", "1", "coding", "", "stopped"}, pauseUsage},
		{[]string{"pause", "1", "build", "1", "coding", "-", " "}, pauseUsage},
		{[]string{"pause", "0", "build", "1", "coding", "-", "stopped"}, "positive integer"},
		{[]string{"pause", "1", "build", "0", "coding", "-", "stopped"}, "positive integer"},
		{[]string{"unpause", "1", "build", "1"}, pauseUsage},
		{[]string{"unpause", "1", "build", "1", "resume", "extra"}, pauseUsage},
		{[]string{"unpause", "1", "build", "1", "\t"}, pauseUsage},
		{[]string{"unpause", "1", "build", "latest", "resume"}, "positive integer"},
		{[]string{"unpause", "-1", "build", "1", "resume"}, "positive integer"},
	} {
		out.Reset()
		err := run(t.Context(), append(prefix, tc.args...), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Errorf("%q: err=%v stdout=%q, want error containing %q and no stdout", tc.args, err, out.String(), tc.want)
		}
	}
}
