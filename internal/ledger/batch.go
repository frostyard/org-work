package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
)

// ParseBatch decodes the operator's explicit selection. No title search, wildcard,
// or implicit selection of all proposed/accepted work is allowed.
func ParseBatch(data []byte) ([]Approval, error) {
	var entries []json.RawMessage
	if err := json.Unmarshal(data, &entries); err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, errors.New("approval batch must be a nonempty array")
	}
	approvals := make([]Approval, 0, len(entries))
	for i, entry := range entries {
		m, err := object(entry, "plan", "revision", "manifest")
		if err != nil {
			return nil, fmt.Errorf("batch entry %d: %w", i+1, err)
		}
		var a Approval
		if err := json.Unmarshal(m["plan"], &a.Plan); err != nil || a.Plan < 1 {
			return nil, fmt.Errorf("batch entry %d: expected a positive plan ID", i+1)
		}
		a.Revision, err = stringField(m, "revision")
		if err != nil {
			return nil, err
		}
		a.Manifest = m["manifest"]
		if a.Manifest == nil {
			return nil, errors.New("missing manifest")
		}
		approvals = append(approvals, a)
	}
	return approvals, nil
}
