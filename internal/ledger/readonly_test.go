package ledger

import (
	"path/filepath"
	"testing"
)

func TestReadOnlyBoardAndWakeConnection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "missing", "ledger?test.sqlite")
	s, err := OpenReader(p)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	b, err := s.Board(t.Context())
	if err != nil || len(b.Steps) != 0 || b.Limits.Active != 3 {
		t.Fatalf("empty board %#v: %v", b, err)
	}
	if _, err = s.Propose(t.Context(), "operator", "should fail", "write from reader"); err == nil {
		t.Fatal("reader permitted a write")
	}
}
