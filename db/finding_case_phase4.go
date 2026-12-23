package db

import (
	"errors"
	"fmt"
	"strings"
)

// BuildFindingCaseAssetTree aggregates the assets referenced by every member
// of one issue (including duplicate observations and dissolved closures).
func (d *DB) BuildFindingCaseAssetTree(caseID int64) (*FindingAssetTree, error) {
	if caseID <= 0 {
		return nil, ErrFindingCaseNotFound
	}
	c, err := d.GetFindingCaseByID(caseID)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(c.Members))
	for _, m := range c.Members {
		ids = append(ids, m.FindingID)
	}
	if len(ids) == 0 {
		return &FindingAssetTree{Nodes: []FindingAssetNode{}}, nil
	}
	return d.buildFindingAssetTree(FindingFilter{FindingIDs: ids, IncludeDuplicates: true}, findingAssetTreeMaxNodes)
}

// FindingCaseBatchError reports one failed case inside a batch action.
type FindingCaseBatchError struct {
	CaseID int64  `json:"case_id"`
	Error  string `json:"error"`
}

// FindingCaseBatchResult summarizes a batch issue action.
type FindingCaseBatchResult struct {
	Action    string                  `json:"action"`
	Requested int                     `json:"requested"`
	Succeeded int                     `json:"succeeded"`
	Failed    int                     `json:"failed"`
	Errors    []FindingCaseBatchError `json:"errors,omitempty"`
}

const (
	FindingCaseBatchRecompute  = "recompute"
	FindingCaseBatchRegenerate = "regenerate"
	FindingCaseBatchDissolve   = "dissolve"
)

// BatchFindingCaseAction runs a safe bulk action over issue ids. Ids are
// deduplicated and processed in ascending order so locks are always taken in
// the same order. Per-case domain errors are reported without aborting the
// batch.
func (d *DB) BatchFindingCaseAction(action string, ids []int64, actor, reason string) (*FindingCaseBatchResult, error) {
	action = strings.ToLower(strings.TrimSpace(action))
	switch action {
	case FindingCaseBatchRecompute, FindingCaseBatchRegenerate, FindingCaseBatchDissolve:
	default:
		return nil, fmt.Errorf("%w: unknown batch action %q", ErrFindingCaseInvalid, action)
	}
	unique, err := distinctPositiveIDs(ids)
	if err != nil {
		return nil, err
	}
	if len(unique) == 0 {
		return nil, fmt.Errorf("%w: at least one issue id is required", ErrFindingCaseInvalid)
	}
	if len(unique) > 100 {
		return nil, fmt.Errorf("%w: at most 100 issues may be handled in one batch", ErrFindingCaseInvalid)
	}
	reason = normalizeCaseText(reason, findingCaseMaxNote)
	if action == FindingCaseBatchDissolve && reason == "" {
		return nil, fmt.Errorf("%w: dissolving a batch of issues requires a reason", ErrFindingCaseInvalid)
	}
	actor = strings.TrimSpace(actor)
	if actor == "" {
		actor = "operator"
	}
	res := &FindingCaseBatchResult{Action: action, Requested: len(unique)}
	for _, id := range unique {
		var opErr error
		switch action {
		case FindingCaseBatchRecompute:
			_, opErr = d.RecomputeFindingCase(id)
		case FindingCaseBatchRegenerate:
			opErr = d.QueueFindingCaseReport(id)
		case FindingCaseBatchDissolve:
			_, opErr = d.DissolveFindingCase(id, actor, reason)
		}
		if opErr == nil {
			res.Succeeded++
			continue
		}
		if errors.Is(opErr, ErrFindingCaseNotFound) || errors.Is(opErr, ErrFindingCaseConflict) ||
			errors.Is(opErr, ErrFindingCaseInvalid) {
			res.Failed++
			res.Errors = append(res.Errors, FindingCaseBatchError{CaseID: id, Error: normalizeCaseText(opErr.Error(), 300)})
			continue
		}
		return nil, opErr
	}
	return res, nil
}
