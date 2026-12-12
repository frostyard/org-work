package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestRecoverUsage(t *testing.T) {
	var out bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, &out); err != nil || !strings.Contains(out.String(), recoverUsage) {
		t.Fatalf("recover help missing: %v, %s", err, out.String())
	}
	prefix := []string{"--db", filepath.Join(t.TempDir(), "ledger.sqlite"), "recover"}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, recoverUsage},
		{[]string{"1", "build", "1", "park"}, recoverUsage},
		{[]string{"0", "build", "1", "park", "pause"}, "positive integer"},
		{[]string{"1", "build", "-1", "release", "resume"}, "positive integer"},
		{[]string{"1", "build", "latest", "safety-hold", "stop"}, "positive integer"},
		{[]string{"1", "build", "1", "park", "  "}, "reason"},
		{[]string{"1", "build", "1", "resume", "resume"}, recoverUsage},
		{[]string{"1", "build", "1", "release", "resume", ""}, recoverUsage},
		{[]string{"1", "build", "1", "park", "pause", "implementer-test"}, recoverUsage},
		{[]string{"1", "build", "1", "safety-hold", "stop", "implementer-test"}, recoverUsage},
		{[]string{"1", "build", "1", "reassign", "transfer"}, recoverUsage},
		{[]string{"1", "build", "1", "reassign", "transfer", "reviewer-test"}, recoverUsage},
		{[]string{"1", "build", "1", "reassign", "transfer", "implementer-test", "extra"}, recoverUsage},
	} {
		out.Reset()
		err := run(t.Context(), append(prefix, tc.args...), &out)
		if err == nil || !strings.Contains(err.Error(), tc.want) || out.Len() != 0 {
			t.Errorf("recover %q: err=%v, stdout=%q, want error containing %q and no stdout", tc.args, err, out.String(), tc.want)
		}
	}
}
