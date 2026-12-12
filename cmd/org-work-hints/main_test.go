package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"testing"
)

const (
	headA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	headB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	repo  = "org/re.po"
	pr    = "https://github.com/Org/Re.po/pull/17"
)

type executor interface {
	Exec(string, ...any) (sql.Result, error)
}

func exec(t *testing.T, db executor, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func fixture(t *testing.T) (*sql.DB, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ledger #1?mode=rw.sqlite")
	u := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	// No events, briefs, integration, completion conditions or evidence are
	// available to query. No writer or board initialization is needed.
	exec(t, db, `CREATE TABLE plans(id INTEGER PRIMARY KEY, state TEXT);
CREATE TABLE steps(plan INTEGER, key TEXT, state TEXT, sha TEXT, repo TEXT, pr TEXT, kind TEXT DEFAULT 'code', PRIMARY KEY(plan,key))`)
	return db, path
}

func step(t *testing.T, db *sql.DB, plan int, key, state string, sha, url any) {
	t.Helper()
	exec(t, db, `INSERT INTO steps(plan,key,state,sha,repo,pr) VALUES(?,?,?,?,?,?)`, plan, key, state, sha, repo, url)
}

func poll(t *testing.T, path string) string {
	t.Helper()
	var b bytes.Buffer
	if err := run([]string{"--db", path}, &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestApprovedOnlySortedProjection(t *testing.T) {
	db, path := fixture(t)
	exec(t, db, `INSERT INTO plans VALUES(1,'proposed'),(2,'accepted'),(3,'completed'),(4,'approved'),(10,'approved')`)
	for _, p := range []int{1, 2, 3, 9} { // Includes orphaned work.
		step(t, db, p, "unapproved", "review", headA, nil)
		step(t, db, p, "unapproved-pr", "ready-for-human", headB, pr)
	}
	for _, state := range []string{"queued", "coding", "reviewed", "ci", "done"} {
		step(t, db, 4, state, state, headB, pr)
	}
	step(t, db, 10, "a", "review", headA, nil)
	step(t, db, 4, "z", "review", headB, pr) // Retained PR is not part of a review hint.
	step(t, db, 4, "a", "ready-for-human", headA, pr)
	exec(t, db, `ALTER TABLE steps ADD COLUMN brief TEXT DEFAULT 'PRIVATE BRIEF';
ALTER TABLE steps ADD COLUMN integration TEXT DEFAULT '{"content":"PRIVATE ARTIFACT"}';
ALTER TABLE plans ADD COLUMN evidence TEXT DEFAULT 'PRIVATE EVIDENCE';
CREATE TABLE events(evidence TEXT); INSERT INTO events VALUES('PRIVATE REVIEW NOTES')`)
	want := `[{"kind":"human-ready","plan":4,"step":"a","sha":"` + headA + `","pr":"` + pr + `"},{"kind":"review-needed","plan":4,"step":"z","sha":"` + headB + `"},{"kind":"review-needed","plan":10,"step":"a","sha":"` + headA + `"}]` + "\n"
	for range 2 {
		if got := poll(t, path); got != want {
			t.Fatalf("unexpected projection: %s", got)
		}
	}
}

func TestLatestCommittedHead(t *testing.T) {
	db, path := fixture(t)
	exec(t, db, `INSERT INTO plans VALUES(1,'approved')`)
	step(t, db, 1, "s", "ready-for-human", headA, pr)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	exec(t, tx, `UPDATE steps SET state='review',sha=?`, headB)
	check := func(kind, head, url string) {
		t.Helper()
		var result []hint
		if err := json.Unmarshal([]byte(poll(t, path)), &result); err != nil || len(result) != 1 || result[0] != (hint{kind, 1, "s", head, url}) {
			t.Fatalf("unexpected snapshot: %+v (%v)", result, err)
		}
	}
	check("human-ready", headA, pr)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	check("review-needed", headB, "")
	exec(t, db, `UPDATE steps SET state='reviewed'`)
	if got := poll(t, path); got != "[]\n" {
		t.Fatal(got)
	}
}

func TestMalformedRows(t *testing.T) {
	db, path := fixture(t)
	exec(t, db, `INSERT INTO plans VALUES(1,'approved'),(-1,'approved')`)
	step(t, db, -1, "negative", "review", headA, nil)
	step(t, db, 1, "private\ntext", "review", headA, nil)
	step(t, db, 1, "badsha", "review", headA[:39], nil)
	step(t, db, 1, "nullsha", "review", nil, nil)
	step(t, db, 1, "upper", "review", "A"+headA[1:], nil)
	step(t, db, 1, "blob", "review", []byte(headA), nil)
	step(t, db, 1, "nullpr", "ready-for-human", headA, nil)
	step(t, db, 1, "bad-retained-pr", "review", headA, "secret")
	step(t, db, 1, "manual", "review", headA, nil)
	exec(t, db, `UPDATE steps SET kind='manual' WHERE key='manual'`)
	if got := poll(t, path); got != "[]\n" {
		t.Fatal(got)
	}
}

func TestPRMustBeCanonicalAndAssigned(t *testing.T) {
	db, path := fixture(t)
	exec(t, db, `INSERT INTO plans VALUES(1,'approved')`)
	step(t, db, 1, "s", "ready-for-human", headA, pr)
	for _, bad := range []string{
		"", "http://github.com/org/re.po/pull/17", "HTTPS://github.com/org/re.po/pull/17",
		"https://gitHub.com/org/re.po/pull/17", "https://github.com:443/org/re.po/pull/17",
		"https://github.com@evil.test/org/re.po/pull/17", "https://github.com.evil.test/org/re.po/pull/17",
		"https://github.com/other/re.po/pull/17", "https://github.com/org/re.po2/pull/17",
		"https://github.com/org/re.po/Pull/17", "https://github.com/org/re.po/pull/0", "https://github.com/org/re.po/pull/01",
		pr + "/", pr + "?secret", pr + "#secret", pr + "\n", "https://github.com/org/%72e.po/pull/17",
	} {
		exec(t, db, `UPDATE steps SET pr=?`, bad)
		if got := poll(t, path); got != "[]\n" {
			t.Errorf("accepted %q", bad)
		}
	}
	exec(t, db, `UPDATE steps SET repo='org/..', pr='https://github.com/org/../pull/17'`)
	if got := poll(t, path); got != "[]\n" {
		t.Fatal(got)
	}
}

func TestReadOnly(t *testing.T) {
	db, path := fixture(t)
	exec(t, db, `INSERT INTO plans VALUES(1,'approved')`)
	step(t, db, 1, "s", "review", headA, nil)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	poll(t, path)
	r, err := openReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var queryOnly int
	if err := r.QueryRow(`PRAGMA query_only`).Scan(&queryOnly); err != nil || queryOnly != 1 {
		t.Fatalf("query_only=%d, err=%v", queryOnly, err)
	}
	exec(t, r, `PRAGMA query_only=OFF`) // mode=ro must independently forbid writes.
	if _, err := r.Exec(`DELETE FROM steps`); err == nil {
		t.Fatal("database was opened writable")
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("ledger changed", err)
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("unexpected side files", entries, err)
	}
}

func TestNoBootstrapOrRepair(t *testing.T) {
	dir := t.TempDir()
	empty, bad := filepath.Join(dir, "empty"), filepath.Join(dir, "bad")
	for path, content := range map[string]string{empty: "", bad: "private data"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{nil, {"--db", "relative"}, {"--db", "file:/bogus?mode=rwc"}, {"--db", dir}, {"--db", empty}, {"--db", bad}, {"--db", filepath.Join(dir, "missing")}, {"--db", filepath.Join(dir, "absent", "missing")}, {"--db", empty, "board"}} {
		var b bytes.Buffer
		if err := run(args, &b); err == nil || b.Len() != 0 {
			t.Errorf("args %q: err=%v, stdout=%q", args, err, b.String())
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 2 {
		t.Fatal("created a missing file or directory", entries, err)
	}
	for path, want := range map[string]string{empty: "", bad: "private data"} {
		if data, err := os.ReadFile(path); err != nil || string(data) != want {
			t.Fatal("unexpected repair", path, err)
		}
	}
}
