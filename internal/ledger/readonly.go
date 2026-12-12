package ledger

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
)

// OpenReader uses SQLite mode=ro, including for the observer MCP process and
// polls. A missing or zero-byte DB is bootstrapped once, as required for all
// entry points. An existing nonempty DB is never repaired by a reader.
func OpenReader(path string) (*Store, error) {
	if path == ":memory:" {
		return Open(path)
	} // A new private DB on every open.
	if path == "" {
		return nil, errors.New("empty database path")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if os.IsNotExist(err) || (err == nil && info.Size() == 0) {
		s, e := Open(abs)
		if e != nil {
			return nil, e
		}
		if e = s.Close(); e != nil {
			return nil, e
		}
	} else if err != nil {
		return nil, err
	}
	return openReadOnly(abs)
}

// OpenExistingReader never bootstraps or migrates. Unlike OpenReader it is
// suitable for a public, read-only surface that must not create a ledger.
func OpenExistingReader(path string) (*Store, error) {
	if path == "" || path == ":memory:" {
		return nil, errors.New("dashboard requires an existing ledger file")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return nil, fmt.Errorf("open existing ledger: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, fmt.Errorf("ledger %q is not a nonempty regular file", abs)
	}
	return openReadOnly(abs)
}

func openReadOnly(abs string) (*Store, error) {
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=busy_timeout(15000)&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &Store{db: db}, nil
}
