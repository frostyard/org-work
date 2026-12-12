package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
)

var implementerID = regexp.MustCompile(`^implementer-[a-z0-9][a-z0-9_-]{0,18}$`)
var modelID = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*/[A-Za-z0-9][A-Za-z0-9._:/-]*$`)

// Load an explicit allowlist at launch. Do not silently accept a typo, duplicate
// entry, empty/unconfigured model, or a caller-supplied path inside a tool call.
func loadRoster(path string) (map[string]string, error) {
	if path == "" {
		return nil, errors.New("orchestrator requires --roster FILE")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	st, e := f.Stat()
	if e != nil || !st.Mode().IsRegular() || st.Size() > 64<<10 {
		return nil, errors.New("expected a small regular roster file")
	}
	d := json.NewDecoder(io.LimitReader(f, 65537))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return nil, errors.New("roster must be a JSON object")
	}
	m := map[string]string{}
	for d.More() {
		t, e = d.Token()
		a, ok := t.(string)
		if e != nil || !ok || !implementerID.MatchString(a) {
			return nil, errors.New("invalid implementer actor")
		}
		if _, ok := m[a]; ok {
			return nil, fmt.Errorf("duplicate implementer %s", a)
		}
		var model string
		if e = d.Decode(&model); e != nil || len(model) > 256 || !modelID.MatchString(model) {
			return nil, fmt.Errorf("invalid model for %s", a)
		}
		m[a] = model
	}
	if _, e = d.Token(); e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, errors.New("unexpected data after roster")
	}
	if len(m) == 0 {
		return nil, errors.New("empty implementer roster")
	}
	return m, nil
}
