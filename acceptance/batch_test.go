package acceptance_test

import "testing"

func TestOperatorBatchesAreExplicitAndAtomic(t *testing.T) {
	w := fresh(t)
	p, q, unselected := w.propose(), w.propose(), w.propose()
	w.bad("accept-batch")
	w.bad("accept-batch", id(p), id(q+100))
	equal(t, w.state(p), "proposed")
	equal(t, actions(w.log(p)), []string{"proposed"})
	w.ok("accept-batch", id(p), id(q))
	entry := func(plan int, key string) obj {
		return obj{"plan": plan, "revision": revision, "manifest": []obj{step(key, "acme/lib")}}
	}
	// First entry is valid; the second plan still lacks the human acceptance.
	w.bad("approve-batch", w.file([]obj{entry(p, "first"), entry(unselected, "not-authorized")}))
	equal(t, w.state(p), "accepted")
	equal(t, w.board().Steps, []obj{})
	equal(t, actions(w.log(p)), []string{"proposed", "accepted"})
	w.ok("approve-batch", w.file([]obj{entry(q, "second"), entry(p, "first")}))
	board := w.board()
	equal(t, len(board.Steps), 2)
	equal(t, board.Steps[0]["plan"], float64(p))
	equal(t, board.Steps[0]["key"], "first")
	equal(t, board.Steps[1]["plan"], float64(q))
	equal(t, board.Steps[1]["key"], "second")
	for _, plan := range []int{p, q} {
		equal(t, w.state(plan), "approved")
		equal(t, actions(w.log(plan)), []string{"proposed", "accepted", "approved"})
	}
	equal(t, w.state(unselected), "proposed")
	equal(t, actions(w.log(unselected)), []string{"proposed"})
}
