package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"
)

var (
	validRevision = regexp.MustCompile(`^https://github\.com/[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+/blob/[a-f0-9]{40}/[^?#[:space:]]+\z`)
	validName     = regexp.MustCompile(`^[A-Za-z0-9_.-]+\z`)
	validRef      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,199}\z`)
	validLabel    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_. -]{0,99}\z`)
)

// Use exact, case-sensitive field names. In particular, never silently let a
// duplicate content/head field override the value the operator saw first.
func object(raw json.RawMessage, allowed ...string) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	tok, err := d.Token()
	if err != nil || tok != json.Delim('{') {
		return nil, errors.New("expected a JSON object")
	}
	known := map[string]bool{}
	for _, k := range allowed {
		known[k] = true
	}
	result := map[string]json.RawMessage{}
	for d.More() {
		t, err := d.Token()
		if err != nil {
			return nil, err
		}
		k, ok := t.(string)
		if !ok || !known[k] {
			return nil, fmt.Errorf("unexpected field %q", k)
		}
		if _, ok := result[k]; ok {
			return nil, fmt.Errorf("duplicate field %q", k)
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return nil, err
		}
		result[k] = v
	}
	if _, err := d.Token(); err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("unexpected data after object")
	}
	return result, nil
}
func stringField(m map[string]json.RawMessage, k string) (string, error) {
	var s *string
	if err := json.Unmarshal(m[k], &s); err != nil || s == nil {
		return "", fmt.Errorf("%s must be a string", k)
	}
	return *s, nil
}
func safeRef(s string) bool {
	if !validRef.MatchString(s) || strings.Contains(s, "..") {
		return false
	}
	for _, p := range strings.Split(s, "/") {
		if p == "" || p[0] == '.' || strings.HasSuffix(p, ".") || strings.HasSuffix(p, ".lock") {
			return false
		}
	}
	return true
}
func integrationConfig(raw json.RawMessage) (*Integration, error) {
	fields := []string{"head", "base", "check", "artifact", "path", "content", "label"}
	m, err := object(raw, fields...)
	if err != nil {
		return nil, err
	}
	v := map[string]string{}
	for _, k := range fields {
		s, err := stringField(m, k)
		if err != nil {
			return nil, err
		}
		v[k] = s
	}
	for _, k := range []string{"head", "base", "path"} {
		if !safeRef(v[k]) {
			return nil, fmt.Errorf("invalid integration %s", k)
		}
	}
	if v["head"] == v["base"] {
		return nil, errors.New("head and base must differ")
	}
	for _, k := range []string{"check", "artifact", "label"} {
		if !validLabel.MatchString(v[k]) {
			return nil, fmt.Errorf("invalid integration %s", k)
		}
	}
	if n := len(v["content"]); n == 0 || n > 65536 {
		return nil, errors.New("integration content must be 1..65536 bytes")
	}
	return &Integration{Head: v["head"], Base: v["base"], Check: v["check"], Artifact: v["artifact"], Path: v["path"], Content: v["content"], Label: v["label"]}, nil
}
func parseStep(raw json.RawMessage) (Step, error) {
	var s Step
	m, err := object(raw, "key", "repo", "brief", "done", "deps", "kind", "integration")
	if err != nil {
		return s, err
	}
	for _, f := range []struct {
		k string
		p *string
	}{{"key", &s.Key}, {"repo", &s.Repo}, {"brief", &s.Brief}, {"done", &s.Done}} {
		*f.p, err = stringField(m, f.k)
		if err != nil {
			return s, err
		}
	}
	parts := strings.Split(s.Repo, "/")
	if len(parts) != 2 || !validName.MatchString(parts[0]) || !validName.MatchString(parts[1]) {
		return s, errors.New("repo must be owner/name")
	}
	s.Repo = strings.ToLower(s.Repo)
	if !validName.MatchString(s.Key) || strings.TrimSpace(s.Brief) == "" || strings.TrimSpace(s.Done) == "" {
		return s, errors.New("invalid key or blank brief/done")
	}
	if err := json.Unmarshal(m["deps"], &s.Deps); err != nil || s.Deps == nil {
		return s, errors.New("deps must be an array of keys")
	}
	s.Kind = "code"
	if _, ok := m["kind"]; ok {
		s.Kind, err = stringField(m, "kind")
		if err != nil {
			return s, err
		}
	}
	if s.Kind != "code" && s.Kind != "manual" {
		return s, errors.New("kind must be code or manual")
	}
	if v, ok := m["integration"]; ok {
		if s.Kind != "code" || parts[0] == "." || parts[0] == ".." || parts[1] == "." || parts[1] == ".." {
			return s, errors.New("invalid repository or kind for integration")
		}
		s.Integration, err = integrationConfig(v)
		if err != nil {
			return s, err
		}
	}
	s.State = "queued"
	s.Blockers = []string{}
	return s, nil
}
func parseApproval(a Approval) ([]Step, error) {
	if !validRevision.MatchString(a.Revision) {
		return nil, errors.New("revision must be an HTTPS GitHub blob URL pinned to a 40-character lowercase SHA")
	}
	if !utf8.Valid(a.Manifest) {
		return nil, errors.New("manifest is not UTF-8")
	}
	var rows []json.RawMessage
	if err := json.Unmarshal(a.Manifest, &rows); err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errors.New("empty manifest")
	}
	steps := make([]Step, 0, len(rows))
	remaining := map[string]int{}
	dependents := map[string][]string{}
	var ready []string
	for i, r := range rows {
		s, err := parseStep(r)
		if err != nil {
			return nil, fmt.Errorf("step %d: %w", i+1, err)
		}
		if _, ok := remaining[s.Key]; ok {
			return nil, fmt.Errorf("duplicate key %q", s.Key)
		}
		s.Plan = a.Plan
		steps = append(steps, s)
		remaining[s.Key] = len(s.Deps)
		if len(s.Deps) == 0 {
			ready = append(ready, s.Key)
		}
		for _, k := range s.Deps {
			dependents[k] = append(dependents[k], s.Key)
		}
	}
	for k := range dependents {
		if _, ok := remaining[k]; !ok {
			return nil, fmt.Errorf("unknown dependency %q", k)
		}
	}
	for i := 0; i < len(ready); i++ {
		for _, k := range dependents[ready[i]] {
			remaining[k]--
			if remaining[k] == 0 {
				ready = append(ready, k)
			}
		}
	}
	if len(ready) != len(steps) {
		return nil, errors.New("dependency cycle")
	}
	return steps, nil
}
