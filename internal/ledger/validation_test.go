package ledger

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestManifestValidationAndExactBytes(t *testing.T) {
	data, err := os.ReadFile("../../examples/contract.json")
	if err != nil {
		t.Fatal(err)
	}
	a := Approval{Plan: 1, Revision: "https://github.com/example/repo/blob/" + strings.Repeat("a", 40) + "/plan.md", Manifest: data}
	rows, err := parseApproval(a)
	if err != nil || len(rows) != 3 || rows[0].Integration.Content != "v2\n" {
		t.Fatalf("unexpected result %v / %v", rows, err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(data, &entries); err != nil {
		t.Fatal(err)
	}
	ints := entries[0]["integration"].(map[string]any)
	for _, tc := range []struct {
		k string
		v any
	}{{"head", "bad.lock/sub"}, {"head", "bad//sub"}, {"head", ".hide"}, {"head", "main"}, {"path", "a/b../c"}, {"base", "ok/.git/file"}, {"artifact", "x\n"}, {"label", false}, {"content", ""}, {"content", strings.Repeat("é", 32769)}, {"extra", "not allowed"}} {
		old, ok := ints[tc.k]
		ints[tc.k] = tc.v
		a.Manifest, _ = json.Marshal(entries)
		if _, err := parseApproval(a); err == nil {
			t.Errorf("accepted invalid %s", tc.k)
		}
		if ok {
			ints[tc.k] = old
		} else {
			delete(ints, tc.k)
		}
	}
	a.Manifest = []byte(strings.Replace(string(data), `"head":"contract-v2"`, `"head":"deceptive","head":"contract-v2"`, 1))
	if _, err := parseApproval(a); err == nil {
		t.Error("duplicate integration field")
	}
	a.Manifest = data
	a.Revision = "https://github.com/example/repo/blob/main/plan.md"
	if _, err := parseApproval(a); err == nil {
		t.Error("accepted unpinned revision")
	}
}
func TestExplicitBatchFormat(t *testing.T) {
	for _, bad := range []string{`null`, `[]`, `[{"plan":1,"plan":2,"revision":"x","manifest":[]}]`, `[{"plan":"*","revision":"x","manifest":[]}]`, `[{"plan":1,"revision":"x","manifest":[],"all":true}]`} {
		if _, err := ParseBatch([]byte(bad)); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
