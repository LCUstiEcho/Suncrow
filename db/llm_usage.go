package db

import (
	"database/sql"
	"sort"
	"strconv"
	"time"
)

// LLMUsage is one lightweight LLM-call metering row — the always-on usage ledger,
// distinct from llm_records (which stores full request/response bodies and is a
// gated debug feature). One row per completion call, written on both success and
// error, so token accounting is complete even for interrupted/failed runs. Carries
// only the dimensions needed to slice token spend (model / profile / task / agent),
// never any prompt or response content.
type LLMUsage struct {
	TaskID        string `json:"task_id"`        // task registry id (matches llm_records.task_id)
	ExplorationID int64  `json:"exploration_id"` // exploration id parsed from the session (0 = unknown/non-task)
	Worker        string `json:"worker"`         // agent lane: worker / planner / mainagent / goals
	Model         string `json:"model"`
	ProfileName   string `json:"profile_name"`
	LatencyMs     int    `json:"latency_ms"`
	InputTokens   int    `json:"input_tokens"`
	OutputTokens  int    `json:"output_tokens"`
	CacheRead     int    `json:"cache_read"`
	CacheWrite    int    `json:"cache_write"`
	Status        string `json:"status"` // ok | error
}

// EnsureLLMUsageTable creates the llm_usage metering table if it does not exist,
// by re-running the idempotent migration 0002_llm_usage.sql (see
// EnsureLLMRecordsTable for the locking rule).
func (d *DB) EnsureLLMUsageTable() error {
	return d.execEmbeddedMigration(llmUsageMigration)
}

// TaskLLMSpend is the token and turn total the in-memory task ledger would
// already have counted. One row is one turn. The ledger sees planner and worker
// completions, plus judge and compactor calls made on those contexts. Main-agent
// chat, goal decomposition, and side questions write llm_usage rows for the same
// task and never enter the ledger, so they are left out: counting them would
// tighten the turn cap after a restart. Cache read and write are not added:
// input_tokens already includes them. Every status counts, because a failed call
// is metered too.
func (d *DB) TaskLLMSpend(taskID string) (tokens, turns int64, err error) {
	if d == nil || taskID == "" {
		return 0, 0, nil
	}
	err = d.QueryRow(`SELECT COALESCE(SUM(input_tokens + output_tokens), 0), COUNT(*)
FROM llm_usage
WHERE task_id=$1 AND worker IN ('planner', 'worker', 'judge', 'compactor')`, taskID).Scan(&tokens, &turns)
	return tokens, turns, err
}

// InsertLLMUsage appends one metering row. Best-effort: callers log and continue on
// error (a lost metering row must never break the LLM call).
func (d *DB) InsertLLMUsage(u *LLMUsage) error {
	var expID any
	if u.ExplorationID > 0 {
		expID = u.ExplorationID
	}
	_, err := d.Exec(`
INSERT INTO llm_usage(task_id, exploration_id, worker, model, profile_name, latency_ms, input_tokens, output_tokens, cache_read, cache_write, status)
VALUES (NULLIF($1,''),$2,NULLIF($3,''),NULLIF($4,''),NULLIF($5,''),$6,$7,$8,$9,$10,$11)`,
		u.TaskID, expID, u.Worker, u.Model, u.ProfileName,
		u.LatencyMs, u.InputTokens, u.OutputTokens, u.CacheRead, u.CacheWrite, u.Status)
	return err
}

// TokenByModel aggregates a task's LLM token usage grouped by model, most-used
// first, from the always-on llm_usage ledger. taskID is the task registry id.
// Accurate even with per-agent model bindings, pool rotation/failover, and
// interrupted runs, since every call (success or error) is metered.
func (d *DB) TokenByModel(taskID string) ([]ModelTokenStat, error) {
	// Keep the predicate sargable for non-empty task IDs so PostgreSQL can use
	// idx_llm_usage_model(task_id, model) instead of sequentially scanning the
	// table via COALESCE(task_id, '').
	var (
		rows *sql.Rows
		err  error
	)
	if taskID == "" {
		rows, err = d.Query(`
SELECT COALESCE(NULLIF(model,''),'(unknown)') AS model, COUNT(*) AS calls,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE task_id IS NULL OR task_id = ''
GROUP BY model
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC, model`)
	} else {
		rows, err = d.Query(`
SELECT COALESCE(NULLIF(model,''),'(unknown)') AS model, COUNT(*) AS calls,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE task_id = $1
GROUP BY model
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC, model`, taskID)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelTokenStat{}
	for rows.Next() {
		var m ModelTokenStat
		if err := rows.Scan(&m.Model, &m.Calls, &m.InputTokens, &m.OutputTokens,
			&m.CacheReadTokens, &m.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// ProfileUsage aggregates the whole ledger's token spend for one LLM profile
// (global, all tasks). Powers the dashboard's per-profile token card (new source).
type ProfileUsage struct {
	ProfileName      string `json:"profile_name"`
	Calls            int    `json:"calls"`
	Tasks            int    `json:"tasks"`
	InputTokens      int    `json:"input_tokens"`
	OutputTokens     int    `json:"output_tokens"`
	CacheReadTokens  int    `json:"cache_read_tokens"`
	CacheWriteTokens int    `json:"cache_write_tokens"`
	// Cost is set only when the profile carries at least one price; nil = not
	// priced. The API's price_currency setting gives it a unit.
	Cost *float64 `json:"cost,omitempty"`
}

// UsageByProfile returns global token spend grouped by profile name, most-used
// first. profile_name may be empty for calls made on env/non-persisted configs.
func (d *DB) UsageByProfile() ([]ProfileUsage, error) {
	return d.UsageByProfileDays(0)
}

// UsageByProfileDays is UsageByProfile scoped to the last days (0 = all time).
// Cold archives carry only all-time profile totals, so they are merged only in
// the all-time view; period views stay internally consistent with model/task
// rankings.
func (d *DB) UsageByProfileDays(days int) ([]ProfileUsage, error) {
	where := ""
	var args []any
	if days > 0 {
		where = " WHERE ts >= now() - ($1 * interval '1 day')"
		args = append(args, days)
	}
	rows, err := d.Query(`
SELECT COALESCE(profile_name,'') AS profile_name, COUNT(*) AS calls,
       COUNT(DISTINCT task_id) AS tasks,
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage`+where+`
GROUP BY profile_name
ORDER BY SUM(input_tokens) + SUM(output_tokens) DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileUsage{}
	for rows.Next() {
		var p ProfileUsage
		if err := rows.Scan(&p.ProfileName, &p.Calls, &p.Tasks,
			&p.InputTokens, &p.OutputTokens, &p.CacheReadTokens, &p.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	byName := make(map[string]ProfileUsage, len(out))
	for _, current := range out {
		byName[current.ProfileName] = current
	}
	if days <= 0 {
		archived, err := d.archivedTaskAggregates()
		if err != nil {
			return nil, err
		}
		for _, aggregate := range archived {
			for _, cold := range aggregate.TokenProfiles {
				current := byName[cold.ProfileName]
				current.ProfileName = cold.ProfileName
				current.Calls += cold.Calls
				current.Tasks += cold.Tasks
				current.InputTokens += cold.InputTokens
				current.OutputTokens += cold.OutputTokens
				current.CacheReadTokens += cold.CacheReadTokens
				current.CacheWriteTokens += cold.CacheWriteTokens
				byName[cold.ProfileName] = current
			}
		}
	}
	out = out[:0]
	for _, current := range byName {
		out = append(out, current)
	}
	if err := d.applyCost(out); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		left := out[i].InputTokens + out[i].OutputTokens
		right := out[j].InputTokens + out[j].OutputTokens
		if left != right {
			return left > right
		}
		return out[i].ProfileName < out[j].ProfileName
	})
	return out, nil
}

// ProfileDayUsage is one (profile, UTC calendar day) token bucket for the daily
// chart. Unlike the activity-based chart, ts is the real call time, so this is
// actual per-day consumption rather than tokens bucketed by task creation date.
type ProfileDayUsage struct {
	ProfileName      string   `json:"profile_name"`
	Date             string   `json:"date"` // YYYY-MM-DD (UTC)
	Calls            int      `json:"calls"`
	Tasks            int      `json:"tasks"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	Cost             *float64 `json:"cost,omitempty"`
}

// UsageDaily returns per-(profile, day) token buckets for the past `days` days
// (default 365 when days<=0), so the dashboard can slice by profile + range.
func (d *DB) UsageDaily(days int) ([]ProfileDayUsage, error) {
	if days <= 0 {
		days = 365
	}
	rows, err := d.Query(`
SELECT COALESCE(profile_name,'') AS profile_name,
       to_char(ts AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
       COUNT(*), COUNT(DISTINCT task_id),
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE ts >= now() - ($1 * interval '1 day')
GROUP BY profile_name, day
ORDER BY day`, days)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProfileDayUsage{}
	for rows.Next() {
		var p ProfileDayUsage
		if err := rows.Scan(&p.ProfileName, &p.Date, &p.Calls, &p.Tasks,
			&p.InputTokens, &p.OutputTokens, &p.CacheReadTokens, &p.CacheWriteTokens); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	archived, err := d.archivedTaskAggregates()
	if err != nil {
		return nil, err
	}
	cutoff := time.Now().UTC().AddDate(0, 0, -days).Format("2006-01-02")
	byKey := make(map[string]ProfileDayUsage, len(out))
	for _, current := range out {
		byKey[current.ProfileName+"\x00"+current.Date] = current
	}
	for _, aggregate := range archived {
		for _, cold := range aggregate.TokenDaily {
			if cold.Date < cutoff {
				continue
			}
			key := cold.ProfileName + "\x00" + cold.Date
			current := byKey[key]
			current.ProfileName = cold.ProfileName
			current.Date = cold.Date
			current.Calls += cold.Calls
			current.Tasks += cold.Tasks
			current.InputTokens += cold.InputTokens
			current.OutputTokens += cold.OutputTokens
			current.CacheReadTokens += cold.CacheReadTokens
			current.CacheWriteTokens += cold.CacheWriteTokens
			byKey[key] = current
		}
	}
	out = out[:0]
	for _, current := range byKey {
		out = append(out, current)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Date != out[j].Date {
			return out[i].Date < out[j].Date
		}
		return out[i].ProfileName < out[j].ProfileName
	})
	if err := d.applyDailyCost(out); err != nil {
		return nil, err
	}
	return out, nil
}

// ModelUsage is one model's token/cost bucket over the requested window.
type ModelUsage struct {
	Model            string   `json:"model"`
	Calls            int      `json:"calls"`
	Tasks            int      `json:"tasks"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	Cost             *float64 `json:"cost,omitempty"`
}

// UsageByModel returns global token spend grouped by model. Cost is computed by
// first grouping each model by profile, then applying that profile's prices and
// re-aggregating, because a model name can be served by more than one profile.
func (d *DB) UsageByModel(days int) ([]ModelUsage, error) {
	where := ""
	var args []any
	if days > 0 {
		where = " AND ts >= now() - ($1 * interval '1 day')"
		args = append(args, days)
	}
	rows, err := d.Query(`
SELECT COALESCE(NULLIF(model,''),'(unknown)') AS model, COALESCE(profile_name,'') AS profile_name,
       COUNT(*), COUNT(DISTINCT task_id),
       COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage WHERE true`+where+`
GROUP BY model, profile_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices, err := d.llmProfilePrices()
	if err != nil {
		return nil, err
	}
	type bucket struct {
		usage  ModelUsage
		cost   float64
		priced bool
	}
	byModel := map[string]*bucket{}
	for rows.Next() {
		var model, profile string
		var calls, tasks, input, output, cacheRead, cacheWrite int
		if err := rows.Scan(&model, &profile, &calls, &tasks, &input, &output, &cacheRead, &cacheWrite); err != nil {
			return nil, err
		}
		b := byModel[model]
		if b == nil {
			b = &bucket{usage: ModelUsage{Model: model}}
			byModel[model] = b
		}
		b.usage.Calls += calls
		b.usage.Tasks += tasks
		b.usage.InputTokens += input
		b.usage.OutputTokens += output
		b.usage.CacheReadTokens += cacheRead
		b.usage.CacheWriteTokens += cacheWrite
		if p, ok := prices[profile]; ok {
			b.cost += p.cost(input, output, cacheRead, cacheWrite)
			b.priced = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]ModelUsage, 0, len(byModel))
	for _, b := range byModel {
		if b.priced {
			cost := b.cost
			b.usage.Cost = &cost
		}
		out = append(out, b.usage)
	}
	sort.Slice(out, func(i, j int) bool {
		left := out[i].InputTokens + out[i].OutputTokens
		right := out[j].InputTokens + out[j].OutputTokens
		if left != right {
			return left > right
		}
		return out[i].Model < out[j].Model
	})
	return out, nil
}

// TaskUsage is one task's token/cost bucket over the requested window.
type TaskUsage struct {
	TaskID           string   `json:"task_id"`
	TaskName         string   `json:"task_name,omitempty"`
	Calls            int      `json:"calls"`
	InputTokens      int      `json:"input_tokens"`
	OutputTokens     int      `json:"output_tokens"`
	CacheReadTokens  int      `json:"cache_read_tokens"`
	CacheWriteTokens int      `json:"cache_write_tokens"`
	Cost             *float64 `json:"cost,omitempty"`
}

// UsageByTask returns the most expensive tasks (by tokens) in the window. Calls
// without a task id are folded into the "(untracked)" bucket.
func (d *DB) UsageByTask(days, limit int) ([]TaskUsage, error) {
	if limit <= 0 {
		limit = 20
	}
	if limit > 100 {
		limit = 100
	}
	where := ""
	args := []any{}
	if days > 0 {
		where = " AND u.ts >= now() - ($1 * interval '1 day')"
		args = append(args, days)
	}
	rows, err := d.Query(`
SELECT COALESCE(NULLIF(u.task_id,''),'(untracked)') AS task_id,
       COALESCE((SELECT t.name FROM tasks t WHERE t.id::text = NULLIF(u.task_id,'') LIMIT 1),'') AS task_name,
       COALESCE(u.profile_name,'') AS profile_name,
       COUNT(*), COALESCE(SUM(u.input_tokens),0), COALESCE(SUM(u.output_tokens),0),
       COALESCE(SUM(u.cache_read),0), COALESCE(SUM(u.cache_write),0)
FROM llm_usage u WHERE true`+where+`
GROUP BY task_id, task_name, profile_name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prices, err := d.llmProfilePrices()
	if err != nil {
		return nil, err
	}
	type bucket struct {
		usage  TaskUsage
		cost   float64
		priced bool
	}
	byTask := map[string]*bucket{}
	for rows.Next() {
		var taskID, taskName, profile string
		var calls, input, output, cacheRead, cacheWrite int
		if err := rows.Scan(&taskID, &taskName, &profile, &calls, &input, &output, &cacheRead, &cacheWrite); err != nil {
			return nil, err
		}
		b := byTask[taskID]
		if b == nil {
			b = &bucket{usage: TaskUsage{TaskID: taskID, TaskName: taskName}}
			byTask[taskID] = b
		}
		if b.usage.TaskName == "" {
			b.usage.TaskName = taskName
		}
		b.usage.Calls += calls
		b.usage.InputTokens += input
		b.usage.OutputTokens += output
		b.usage.CacheReadTokens += cacheRead
		b.usage.CacheWriteTokens += cacheWrite
		if p, ok := prices[profile]; ok {
			b.cost += p.cost(input, output, cacheRead, cacheWrite)
			b.priced = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]TaskUsage, 0, len(byTask))
	for _, b := range byTask {
		if b.priced {
			cost := b.cost
			b.usage.Cost = &cost
		}
		out = append(out, b.usage)
	}
	sort.Slice(out, func(i, j int) bool {
		left := out[i].InputTokens + out[i].OutputTokens
		right := out[j].InputTokens + out[j].OutputTokens
		if left != right {
			return left > right
		}
		return out[i].TaskID < out[j].TaskID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// JudgeDayUsage is one UTC-day token bucket for the intercept fallback judge,
// for the config page's recent-spend sparkline.
type JudgeDayUsage struct {
	Date         string `json:"date"` // YYYY-MM-DD (UTC)
	Calls        int    `json:"calls"`
	InputTokens  int    `json:"input_tokens"`
	OutputTokens int    `json:"output_tokens"`
}

// JudgeUsage is the cumulative token spend of the intercept fallback judge
// (worker='judge' rows in the always-on ledger), plus a recent daily series.
type JudgeUsage struct {
	Calls            int             `json:"calls"`
	InputTokens      int             `json:"input_tokens"`
	OutputTokens     int             `json:"output_tokens"`
	CacheReadTokens  int             `json:"cache_read_tokens"`
	CacheWriteTokens int             `json:"cache_write_tokens"`
	Daily            []JudgeDayUsage `json:"daily"`
}

// JudgeUsageStats returns the fallback judge's all-time token totals and a
// per-day series over the past `days` days (default 30). Sourced from the
// always-on llm_usage ledger, so it is accurate across pool rotation and
// interrupted/failed judge calls. days only bounds the daily series; totals are
// all-time.
func (d *DB) JudgeUsageStats(days int) (JudgeUsage, error) {
	if days <= 0 {
		days = 30
	}
	var u JudgeUsage
	err := d.QueryRow(`
SELECT COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0),
       COALESCE(SUM(cache_read),0), COALESCE(SUM(cache_write),0)
FROM llm_usage
WHERE worker = 'judge'`).Scan(&u.Calls, &u.InputTokens, &u.OutputTokens,
		&u.CacheReadTokens, &u.CacheWriteTokens)
	if err != nil {
		return JudgeUsage{}, err
	}
	rows, err := d.Query(`
SELECT to_char(ts AT TIME ZONE 'UTC', 'YYYY-MM-DD') AS day,
       COUNT(*), COALESCE(SUM(input_tokens),0), COALESCE(SUM(output_tokens),0)
FROM llm_usage
WHERE worker = 'judge' AND ts >= now() - ($1 * interval '1 day')
GROUP BY day
ORDER BY day`, days)
	if err != nil {
		return JudgeUsage{}, err
	}
	defer rows.Close()
	u.Daily = []JudgeDayUsage{}
	for rows.Next() {
		var day JudgeDayUsage
		if err := rows.Scan(&day.Date, &day.Calls, &day.InputTokens, &day.OutputTokens); err != nil {
			return JudgeUsage{}, err
		}
		u.Daily = append(u.Daily, day)
	}
	if err := rows.Err(); err != nil {
		return JudgeUsage{}, err
	}
	return u, nil
}

// ParseExpID turns the exploration-id segment parsed from a session string into an
// int64 (0 when empty/non-numeric, e.g. chat sessions keyed by conversation id).
func ParseExpID(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

type llmProfilePrices struct{ in, out, cacheRead, cacheWrite float64 }

func (p llmProfilePrices) priced() bool {
	return p.in != 0 || p.out != 0 || p.cacheRead != 0 || p.cacheWrite != 0
}

func (p llmProfilePrices) cost(input, output, cacheRead, cacheWrite int) float64 {
	// Input already includes both cached subsets: Norma normalizes it to
	// input + cache read + cache write (OpenAI prompt_tokens semantics). The
	// fresh share is therefore input minus cache reads minus cache writes;
	// charging either subset at full input price as well bills it twice.
	fresh := max(input-cacheRead-cacheWrite, 0)
	return float64(fresh)/1e6*p.in + float64(output)/1e6*p.out +
		float64(cacheRead)/1e6*p.cacheRead + float64(cacheWrite)/1e6*p.cacheWrite
}

// llmProfilePrices loads the first price row per profile name. llm_usage records
// the name, not the id; duplicate names are a configuration error the operator
// sees as a weird number, not a crash.
func (d *DB) llmProfilePrices() (map[string]llmProfilePrices, error) {
	rows, err := d.Query(`SELECT name, COALESCE(price_input_per_m,0), COALESCE(price_output_per_m,0),
COALESCE(price_cache_read_per_m,0), COALESCE(price_cache_write_per_m,0) FROM llm_profiles`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byName := map[string]llmProfilePrices{}
	seen := map[string]bool{}
	for rows.Next() {
		var name string
		var prices llmProfilePrices
		if err := rows.Scan(&name, &prices.in, &prices.out, &prices.cacheRead, &prices.cacheWrite); err != nil {
			return nil, err
		}
		if !seen[name] {
			byName[name] = prices
			seen[name] = true
		}
	}
	return byName, rows.Err()
}

// applyCost fills Cost on profile buckets.
func (d *DB) applyCost(out []ProfileUsage) error {
	prices, err := d.llmProfilePrices()
	if err != nil {
		return err
	}
	for i := range out {
		price, ok := prices[out[i].ProfileName]
		if !ok || !price.priced() {
			continue
		}
		cost := price.cost(out[i].InputTokens, out[i].OutputTokens, out[i].CacheReadTokens, out[i].CacheWriteTokens)
		out[i].Cost = &cost
	}
	return nil
}

// applyDailyCost fills Cost on profile-day buckets.
func (d *DB) applyDailyCost(out []ProfileDayUsage) error {
	prices, err := d.llmProfilePrices()
	if err != nil {
		return err
	}
	for i := range out {
		price, ok := prices[out[i].ProfileName]
		if !ok || !price.priced() {
			continue
		}
		cost := price.cost(out[i].InputTokens, out[i].OutputTokens, out[i].CacheReadTokens, out[i].CacheWriteTokens)
		out[i].Cost = &cost
	}
	return nil
}
