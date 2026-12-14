package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/LCUstiEcho/suncrow/agent"
)

type taskBudgetSpendDTO struct {
	Tokens int64 `json:"tokens"`
	Turns  int64 `json:"turns"`
}

type taskBudgetLimitDTO struct {
	Configured bool                    `json:"configured"`
	Tokens     *int64                  `json:"tokens"`
	Turns      *int64                  `json:"turns"`
	Remaining  *taskBudgetRemainingDTO `json:"remaining"`
}

type taskBudgetRemainingDTO struct {
	Tokens *int64 `json:"tokens"`
	Turns  *int64 `json:"turns"`
}

type taskBudgetStatusDTO struct {
	Configured      bool               `json:"configured"`
	State           string             `json:"state"` // unlimited | healthy | at_margin | exhausted
	Task            taskBudgetLimitDTO `json:"task"`
	Spent           taskBudgetSpendDTO `json:"spent"`
	Estimate        taskBudgetSpendDTO `json:"worker_estimate"`
	PlannerEstimate taskBudgetSpendDTO `json:"planner_estimate"`
	Wrapup          bool               `json:"wrapup"`
	OverrideTokens  int64              `json:"override_tokens"`
	OverrideTurns   int64              `json:"override_turns"`
	DefaultTokens   int64              `json:"default_tokens"`
	DefaultTurns    int64              `json:"default_turns"`
}

func budgetLimit(n int64) *int64 {
	if n == agent.Unlimited {
		return nil
	}
	v := n
	return &v
}

// taskBudgetStatus returns the live budget snapshot for the detail card. It
// deliberately reads llm_usage even when no cap is configured, so the card can
// show spend before an operator turns budgets on.
func (s *Server) taskBudgetStatus(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	taskNum, err := strconv.ParseInt(id, 10, 64)
	if err != nil || taskNum <= 0 {
		writeErr(w, http.StatusBadRequest, "invalid task id")
		return
	}
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	cfg, err := pg.TaskBudgetConfigFor(taskNum)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, http.StatusNotFound, "task not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	tokens, turns, err := pg.TaskLLMSpend(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	out := taskBudgetStatusDTO{
		Spent:          taskBudgetSpendDTO{Tokens: tokens, Turns: turns},
		OverrideTokens: cfg.OverrideTokens, OverrideTurns: cfg.OverrideTurns,
		DefaultTokens: cfg.DefaultTokens, DefaultTurns: cfg.DefaultTurns,
		State: "unlimited",
	}
	ledger, err := s.engine.budgetFor(id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if ledger == nil {
		writeJSON(w, http.StatusOK, out)
		return
	}
	state := ledger.State()
	out.Configured = true
	out.State = "healthy"
	if state.HardExhausted {
		out.State = "exhausted"
	} else if state.AtMargin {
		out.State = "at_margin"
	}
	out.Task = taskBudgetLimitDTO{
		Configured: true,
		Tokens:     budgetLimit(state.Task.Tokens),
		Turns:      budgetLimit(state.Task.Turns),
	}
	if state.Remaining.Tokens != agent.Unlimited || state.Remaining.Turns != agent.Unlimited {
		remaining := &taskBudgetRemainingDTO{}
		if state.Remaining.Tokens != agent.Unlimited {
			remaining.Tokens = budgetLimit(state.Remaining.Tokens)
		}
		if state.Remaining.Turns != agent.Unlimited {
			remaining.Turns = budgetLimit(state.Remaining.Turns)
		}
		out.Task.Remaining = remaining
	}
	out.Spent = taskBudgetSpendDTO{Tokens: state.Spent.Tokens, Turns: state.Spent.Turns}
	out.Estimate = taskBudgetSpendDTO{Tokens: state.Estimate.Tokens, Turns: state.Estimate.Turns}
	out.PlannerEstimate = taskBudgetSpendDTO{Tokens: state.PlannerEstimate.Tokens, Turns: state.PlannerEstimate.Turns}
	out.Wrapup = ledger.WrappedUp()
	writeJSON(w, http.StatusOK, out)
}
