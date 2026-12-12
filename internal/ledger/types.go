// Package ledger owns the SQLite state machine. Network I/O never occurs in a ledger transaction.
package ledger

import "encoding/json"

type Plan struct {
	ID       int64   `json:"id"`
	Title    string  `json:"title"`
	Evidence string  `json:"evidence"`
	State    string  `json:"state"`
	Revision *string `json:"revision"`
}
type Integration struct {
	Head     string `json:"head"`
	Base     string `json:"base"`
	Check    string `json:"check"`
	Artifact string `json:"artifact"`
	Path     string `json:"path"`
	Content  string `json:"content"`
	Label    string `json:"label"`
}
type Assignment struct {
	Actor      string `json:"actor"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Reason     string `json:"reason"`
	AssignedBy string `json:"assigned_by"`
}

type Recovery struct {
	Action    string     `json:"action"`
	Reason    string     `json:"reason"`
	Previous  Assignment `json:"previous"`
	Preferred string     `json:"preferred,omitempty"`
	Retired   []string   `json:"retired"`
}

type Hold struct {
	Reason  string `json:"reason"`
	FixPlan int64  `json:"fix_plan,omitempty"`
	FixKey  string `json:"fix_key,omitempty"`
}

type Pause struct {
	Phase  string `json:"phase"`
	Reason string `json:"reason"`
	Event  int64  `json:"event"`
}

type Step struct {
	Plan        int64        `json:"plan"`
	Key         string       `json:"key"`
	Repo        string       `json:"repo"`
	Brief       string       `json:"brief"`
	Done        string       `json:"done"`
	Deps        []string     `json:"deps"`
	Kind        string       `json:"kind"`
	State       string       `json:"state"`
	Coder       *string      `json:"coder"`
	Provider    *string      `json:"provider"`
	SHA         *string      `json:"sha"`
	PR          *string      `json:"pr"`
	Integration *Integration `json:"integration"`
	Blockers    []string     `json:"blockers"`
	Assignment  *Assignment  `json:"assignment,omitempty"`
	Recovery    *Recovery    `json:"recovery,omitempty"`
	Hold        *Hold        `json:"hold,omitempty"`
	Pause       *Pause       `json:"pause,omitempty"`
}
type Limits struct {
	ID       int `json:"id"`
	Active   int `json:"active"`
	Branches int `json:"branches"`
	Human    int `json:"human"`
}
type Board struct {
	Plans  []Plan `json:"plans"`
	Steps  []Step `json:"steps"`
	Limits Limits `json:"limits"`
}
type Event struct {
	ID       int64   `json:"id"`
	Stamp    string  `json:"stamp"`
	Plan     int64   `json:"plan"`
	Step     *string `json:"step"`
	Action   string  `json:"action"`
	Actor    string  `json:"actor"`
	Evidence string  `json:"evidence"`
}
type Approval struct {
	Plan     int64           `json:"plan"`
	Revision string          `json:"revision"`
	Manifest json.RawMessage `json:"manifest"`
}
