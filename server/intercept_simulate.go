package server

import (
	"net/http"
	"strings"
)

// interceptSimulate explains every static rule match for a hypothetical tool
// call. It never executes, approves or persists anything.
func (s *Server) interceptSimulate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ToolName string `json:"tool_name"`
		Input    string `json:"input"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	toolName := strings.TrimSpace(req.ToolName)
	if toolName == "" {
		writeErr(w, 400, "tool_name cannot be empty")
		return
	}
	input := strings.TrimSpace(req.Input)
	if input == "" {
		writeErr(w, 400, "input cannot be empty")
		return
	}
	if utf8Len(input) > 16000 {
		writeErr(w, 400, "input is too long for simulation")
		return
	}
	result, err := s.m.interceptor.Simulate(toolName, []byte(input))
	if err != nil {
		writeErr(w, http.StatusServiceUnavailable, "guardrail policy is unavailable; simulation failed closed")
		return
	}
	if len(result.Input) > 2000 {
		result.Input = truncateText(result.Input, 2000)
	}
	writeJSON(w, 200, result)
}
