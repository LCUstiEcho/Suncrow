package llmrec

import (
	"context"

	"github.com/Autumn-27/norma/llm"
	"github.com/Autumn-27/norma/transcript"
	"github.com/LCUstiEcho/suncrow/db"
)

// RecordUsageOnly meters one model call made outside a wrapped Provider — the
// vision adapter — by writing a single llm_usage row with no request or
// response body (and never an llm_records row), and by feeding the context
// usage sink so task budgets see it. Task/worker/exploration are derived from
// the context exactly like Recorder.Stream does; task runs set
// llmrec.WithTaskID and llmrec.WithWorker on the tool context.
func RecordUsageOnly(ctx context.Context, pg *db.DB, model, profName string, usage llm.Usage, latencyMs int, status string) {
	if ctx == nil {
		ctx = context.Background()
	}
	session := transcript.SessionIDFrom(ctx)
	parsedID, worker := parseSession(session)
	if ov := workerFrom(ctx); ov != "" {
		worker = ov
	}
	expID := db.ParseExpID(parsedID)
	taskID := TaskIDFrom(ctx)
	if taskID == "" {
		taskID = parsedID
	}
	recordUsageRow(pg, ctx, taskID, expID, worker, model, profName, usage, latencyMs, status)
}
