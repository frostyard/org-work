package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRoster(t *testing.T) {
	p := filepath.Join(t.TempDir(), "roster.json")
	for _, s := range []string{`{}`, `null`, `{"reviewer-a":"p/m"}`, `{"implementer-a":"no-provider"}`, `{"implementer-a":"p/m","implementer-a":"q/n"}`, `{"implementer-a":"p/m"} []`} {
		if err := os.WriteFile(p, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := loadRoster(p); err == nil {
			t.Errorf("accepted %s", s)
		}
	}
	if err := os.WriteFile(p, []byte(`{"implementer-deepseek":"deepseek/deepseek-flash"}`), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := loadRoster(p)
	if err != nil || m["implementer-deepseek"] != "deepseek/deepseek-flash" {
		t.Fatal(m, err)
	}
}
