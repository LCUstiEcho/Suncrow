package server

import (
	"context"
	"log"
	"strconv"

	"github.com/LCUstiEcho/suncrow/agent"
	"github.com/LCUstiEcho/suncrow/llmrec"
)

// Hierarchical run budgets (agent/budget.go), off unless an SUNCROW_*_BUDGET_* env
// var is set. Every helper here is a no-op when budgetFor returns nil.

// budgetFor returns the task's budget ledger, created on first use from the env;
// nil when no budget is configured (passthrough).
func (e *Engine) budgetFor(taskID string) *agent.BudgetLedger {
	if v, ok := e.budgets.Load(taskID); ok {
		ledger, _ := v.(*agent.BudgetLedger)
		return ledger
	}
	taskBudget, intentBudget := e.budgetCaps(taskID)
	created := agent.NewBudgetLedger(taskBudget, intentBudget)
	if created == nil {
		return nil
	}
	e.seedBudget(taskID, created)
	v, loaded := e.budgets.LoadOrStore(taskID, created)
	if loaded {
		ledger, _ := v.(*agent.BudgetLedger)
		return ledger
	}
	return created
}

// budgetCaps resolves a task's effective caps: per-task override over the
// global default, with the env-only intent budget as the inner worker cap.
func (e *Engine) budgetCaps(taskID string) (task, intent agent.Budget) {
	task, intent = agent.BudgetsFromEnv()
	if e == nil || e.m == nil || e.m.pg == nil {
		return task, intent
	}
	id, err := strconv.ParseInt(taskID, 10, 64)
	if err != nil || id <= 0 {
		return task, intent
	}
	cfg, err := e.m.pg.TaskBudgetConfigFor(id)
	if err != nil {
		return task, intent
	}
	tokens, turns := cfg.EffectiveTaskBudget()
	// An empty DB configuration keeps the env budget, so existing env-based
	// deployments and tests behave exactly as before the settings existed.
	if tokens == 0 && turns == 0 && cfg.OverrideTokens != -1 && cfg.OverrideTurns != -1 {
		return task, intent
	}
	return agent.NewBudget(tokens, turns), intent
}

// RefreshTaskBudget applies a budget edit to the live ledger, if one exists.
// A task with no ledger will pick up the new caps on its next budget check.
func (e *Engine) RefreshTaskBudget(taskID string) {
	if e == nil {
		return
	}
	task, intent := e.budgetCaps(taskID)
	if v, ok := e.budgets.Load(taskID); ok {
		if ledger, _ := v.(*agent.BudgetLedger); ledger != nil {
			ledger.SetCaps(task, intent)
		}
	}
}

// RefreshAllTaskBudgets applies a changed global default to every live ledger.
// Tasks that already ended keep their ledger until it is removed by the engine;
// applying the new caps there is harmless and keeps their budget card accurate.
func (e *Engine) RefreshAllTaskBudgets() {
	if e == nil {
		return
	}
	e.budgets.Range(func(key, value any) bool {
		taskID, ok := key.(string)
		if !ok {
			return true
		}
		task, intent := e.budgetCaps(taskID)
		if ledger, _ := value.(*agent.BudgetLedger); ledger != nil {
			ledger.SetCaps(task, intent)
		}
		return true
	})
}

// seedBudget rebuilds spent tokens and turns from llm_usage for every new
// ledger. budgetFor calls it on first use, and again after resetSettledRun or
// StopTask deletes the ledger in this same process. The in-memory sink runs
// before the row is inserted, so a call that happens after this seed is
// counted once. A nil ledger means no budget is configured and nothing is read.
// The restore does not rebuild per-worker averages, so the next worker estimate
// starts from the defaults until a worker finishes against this ledger.
func (e *Engine) seedBudget(taskID string, ledger *agent.BudgetLedger) {
	if ledger == nil || e == nil || e.m == nil || e.m.pg == nil || taskID == "" {
		return
	}
	tokens, turns, err := e.m.pg.TaskLLMSpend(taskID)
	if err != nil {
		log.Printf("[budget] task %s: cannot restore spend from llm_usage: %v", taskID, err)
		return
	}
	if tokens == 0 && turns == 0 {
		return
	}
	ledger.RestoreSpend(agent.Spend{Tokens: tokens, Turns: turns})
	log.Printf("[budget] task %s restored %d tokens / %d turns from llm_usage", taskID, tokens, turns)
}

// budgetStop is the enforcement point of a planner round: it logs the remaining
// budget and, once no planner+worker cycle can be afforded any more, starts the
// forced wrap-up (exactly once: the settle sequence with the budget words) and
// reports that the normal round must not run. ctx is the planner loop's context.
func (e *Engine) budgetStop(ctx context.Context, t *Task) bool {
	l := e.budgetFor(t.ID)
	if l == nil {
		return false
	}
	st := l.State()
	log.Printf("[budget] task %s planner round: %s", t.ID, st.Line())
	if st.Plan {
		return false
	}
	if l.BeginWrapup() {
		log.Printf("[budget] task %s cannot afford another planner+worker cycle (planner estimate %d tokens / %d turns, worker estimate %d tokens / %d turns), forced wrap-up",
			t.ID, st.PlannerEstimate.Tokens, st.PlannerEstimate.Turns, st.Estimate.Tokens, st.Estimate.Turns)
		e.settleTask(ctx, t, true)
	}
	return true
}

// budgetRoundCtx attaches a planner round's budget (the one-line remaining
// budget, the wrap-up flag, and its per-round meter) and meters the round's
// own calls into both the round meter and the task ledger.
func (e *Engine) budgetRoundCtx(ctx context.Context, t *Task, wrapup bool) context.Context {
	l := e.budgetFor(t.ID)
	if l == nil {
		return ctx
	}
	m := l.StartPlannerRound(wrapup)
	ctx = agent.WithBudgetRound(ctx, agent.BudgetRound{Line: l.State().Line(), WrapUp: wrapup, Meter: m})
	return llmrec.WithUsageSink(ctx, m.Record)
}

// budgetBlocksClaim reports whether a worker must not claim a new intent: the
// remaining task budget is below one worker's cost estimate, or the wrap-up started.
func (e *Engine) budgetBlocksClaim(taskID string) bool {
	l := e.budgetFor(taskID)
	return l != nil && !l.State().Dispatch
}

// budgetBlocksPlan reports whether a normal planner round (or terminal revival)
// must not start: the remaining task budget cannot cover a planner+worker cycle,
// or the wrap-up has already started.
func (e *Engine) budgetBlocksPlan(taskID string) bool {
	l := e.budgetFor(taskID)
	return l != nil && !l.State().Plan
}

// budgetHardExhausted reports whether lifetime task spend has exceeded the
// configured task budget plus its wrap-up reserve (circuit breaker).
func (e *Engine) budgetHardExhausted(taskID string) bool {
	l := e.budgetFor(taskID)
	return l != nil && l.State().HardExhausted
}

// budgetIntent opens the meter of one worker run: ctx meters its calls and
// clamps its turns; the returned meter feeds the tool hook. nil = no budget.
func (e *Engine) budgetIntent(ctx context.Context, taskID string) (context.Context, *agent.IntentMeter) {
	l := e.budgetFor(taskID)
	if l == nil {
		return ctx, nil
	}
	m := l.StartIntent()
	return llmrec.WithUsageSink(agent.WithIntentMeter(ctx, m), m.Record), m
}
