package db

import (
	"database/sql"
	"errors"
)

// RecordedToolResult is a recorded tool_result activity plus the paired
// tool_use input (when the transcript captured it). Server-side evidence trust
// classification reads both: the tool that produced the output and, for shell
// commands, what program actually ran.
type RecordedToolResult struct {
	ActivityID int64
	Tool       string
	ToolUseID  string
	IsError    bool
	Output     string
	InputTool  string
	Input      string
	HasInput   bool
}

// RecordedToolResult loads one tool_result activity of this exploration and
// its paired tool_use activity (same exploration, same tool_use_id).
func (s *ExplorationStore) RecordedToolResult(activityID int64) (*RecordedToolResult, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("exploration store unavailable")
	}
	r := &RecordedToolResult{ActivityID: activityID}
	err := s.db.QueryRow(`SELECT COALESCE(tool,''), COALESCE(tool_use_id,''), is_error, COALESCE(detail,'')
FROM activity WHERE id=$1 AND exploration_id=$2 AND kind='tool_result'`, activityID, s.expID).
		Scan(&r.Tool, &r.ToolUseID, &r.IsError, &r.Output)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if r.ToolUseID == "" {
		return r, nil
	}
	err = s.db.QueryRow(`SELECT COALESCE(tool,''), COALESCE(detail,'')
FROM activity WHERE exploration_id=$1 AND kind='tool_use' AND tool_use_id=$2 ORDER BY id LIMIT 1`, s.expID, r.ToolUseID).
		Scan(&r.InputTool, &r.Input)
	if err == nil {
		r.HasInput = true
		return r, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	return nil, err
}
