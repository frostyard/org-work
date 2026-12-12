// org-work-hints reports outstanding handoffs from a local org-work ledger.
// Hints are not authorizations: consumers must re-check state and SHA at use.
package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	_ "modernc.org/sqlite"
)

type hint struct {
	Kind string `json:"kind"`
	Plan int64  `json:"plan"`
	Step string `json:"step"`
	SHA  string `json:"sha"`
	PR   string `json:"pr,omitempty"`
}

func openReader(path string) (*sql.DB, error) {
	if !filepath.IsAbs(path) {
		return nil, errors.New("--db must name an absolute path")
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("--db must name an existing nonempty regular file")
	}
	// Escape the *filename*, never interpret it as SQLite URI options. Do not
	// use immutable=1: a writer may be active and we need normal locking.
	u := url.URL{Scheme: "file", Path: path, RawQuery: "mode=ro&_pragma=query_only(1)&_pragma=busy_timeout(5000)&_pragma=temp_store(MEMORY)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, errors.New("cannot open ledger read-only")
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// A single SELECT holds one SQLite read snapshot, including the plan check.
// The live step row, not an earlier event, owns the current head and PR.
// Check storage classes before scanning: SQLite permits BLOBs in TEXT fields
// and database/sql would otherwise convert them to strings.
const candidates = `
SELECT s.plan, s.key, s.state, s.sha, s.repo, s.pr
FROM steps AS s JOIN plans AS p ON p.id = s.plan
WHERE p.state = 'approved' AND s.kind = 'code'
  AND s.state IN ('review', 'ready-for-human')
  AND typeof(s.plan) = 'integer' AND s.plan > 0
  AND typeof(s.key) = 'text' AND typeof(s.sha) = 'text'
  AND typeof(s.repo) = 'text' AND typeof(s.pr) IN ('null', 'text')
ORDER BY s.plan, s.key COLLATE BINARY`

var (
	keyRE  = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)
	shaRE  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	repoRE = regexp.MustCompile(`^[a-z0-9_.-]+/[a-z0-9_.-]+$`)
	prRE   = regexp.MustCompile(`^https://github\.com/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/[1-9][0-9]*$`)
)

func validRepo(repo string) bool {
	owner, name, _ := strings.Cut(repo, "/")
	return repoRE.MatchString(repo) && owner != "." && owner != ".." && name != "." && name != ".."
}

func assignedPR(repo, pr string) bool {
	m := prRE.FindStringSubmatch(pr)
	return m != nil && strings.EqualFold(m[1], repo)
}

func snapshot(db *sql.DB) ([]hint, error) {
	rows, err := db.Query(candidates)
	if err != nil {
		return nil, errors.New("cannot read ledger snapshot")
	}
	defer rows.Close()
	hints := []hint{}
	for rows.Next() {
		var h hint
		var state, repo string
		var pr sql.NullString
		if err := rows.Scan(&h.Plan, &h.Step, &state, &h.SHA, &repo, &pr); err != nil {
			return nil, errors.New("cannot decode ledger snapshot")
		}
		if !keyRE.MatchString(h.Step) || !shaRE.MatchString(h.SHA) || !validRepo(repo) || (pr.Valid && !assignedPR(repo, pr.String)) {
			continue
		}
		switch state {
		case "review":
			h.Kind = "review-needed"
		case "ready-for-human":
			if !pr.Valid {
				continue
			}
			h.Kind, h.PR = "human-ready", pr.String
		default:
			continue
		}
		hints = append(hints, h)
	}
	if rows.Err() != nil {
		return nil, errors.New("incomplete ledger snapshot")
	}
	return hints, nil
}

func run(args []string, out io.Writer) error {
	if len(args) != 2 || args[0] != "--db" {
		return errors.New("usage: org-work-hints --db /absolute/existing/db")
	}
	db, err := openReader(args[1])
	if err != nil {
		return err
	}
	defer db.Close()
	hints, err := snapshot(db)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(hints)
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
