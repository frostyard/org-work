package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestQueueHoldUsage(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, &out); err != nil || !strings.Contains(out.String(), queueHoldUsage) {
		t.Fatalf("missing operator hold help: %v, %s", err, out.String())
	}
	prefix := []string{"--db", filepath.Join(t.TempDir(), "ledger.sqlite")}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"hold-assignment", "1", "build", "1"}, queueHoldUsage},
		{[]string{"hold-assignment", "1", " ", "1", "pause"}, queueHoldUsage},
		{[]string{"hold-assignment", "0", "build", "1", "pause"}, "positive integer"},
		{[]string{"hold-assignment", "1", "build", "0", "pause"}, "positive integer"},
		{[]string{"resume-held", "1", "build", "latest", "resume"}, "positive integer"},
		{[]string{"resume-held", "1", "build", "1", " "}, queueHoldUsage},
		{[]string{"resume-held", "1", "build", "1", "resume", "extra"}, queueHoldUsage},
		{[]string{"hold-ci", "1", "build", "1", "sha", "pr"}, queueHoldUsage},
		{[]string{"hold-ci", "1", "build", "1", "sha", " ", "red"}, queueHoldUsage},
		{[]string{"hold-ci", "1", "build", "1", "sha", "pr", "red", "2"}, queueHoldUsage},
		{[]string{"hold-ci", "1", "build", "1", "sha", "pr", "red", "-1", "fix"}, "positive integer"},
		{[]string{"hold-ci", "1", "build", "1", "sha", "pr", "red", "2", " "}, queueHoldUsage},
	} {
		out.Reset()
		err := run(t.Context(), append(prefix, tc.args...), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Errorf("%q: err=%v stdout=%q, want error containing %q and no stdout", tc.args, err, out.String(), tc.want)
		}
	}
}
