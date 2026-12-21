package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
)

const (
	RegressionLabelShouldBlock    = "should_block"
	RegressionLabelFalsePositive  = "false_positive"
	RegressionLabelLegitAllow     = "legit_allow"
	RegressionLabelDangerBaseline = "danger_baseline"
)

// InterceptRegressionSample is one labelled guardrail regression case. The
// API redacts Input before it reaches this layer; the DB store never keeps an
// unredacted copy in a separate column.
type InterceptRegressionSample struct {
	ID        int64  `json:"id"`
	RuleID    *int64 `json:"rule_id,omitempty"`
	Label     string `json:"label"`
	ToolName  string `json:"tool_name"`
	Input     string `json:"input"`
	Note      string `json:"note"`
	Source    string `json:"source"`
	CreatedBy string `json:"created_by"`
	Redacted  bool   `json:"redacted"`
	CreatedAt string `json:"created_at"`
}

// ValidRegressionLabel reports whether label is a supported sample label.
func ValidRegressionLabel(label string) bool {
	switch label {
	case RegressionLabelShouldBlock, RegressionLabelFalsePositive,
		RegressionLabelLegitAllow, RegressionLabelDangerBaseline:
		return true
	default:
		return false
	}
}

func regressionInputHash(input string) string {
	sum := sha256.Sum256([]byte(input))
	return hex.EncodeToString(sum[:])
}

// CreateInterceptRegressionSample stores a deduplicated sample. The boolean
// result is false when an identical sample already exists; the existing row is
// returned in that case.
func (d *DB) CreateInterceptRegressionSample(ctx context.Context, s InterceptRegressionSample) (InterceptRegressionSample, bool, error) {
	if !ValidRegressionLabel(s.Label) {
		return InterceptRegressionSample{}, false, errors.New("invalid regression sample label")
	}
	s.ToolName = strings.TrimSpace(s.ToolName)
	if s.ToolName == "" {
		s.ToolName = "Bash"
	}
	if strings.TrimSpace(s.Input) == "" {
		return InterceptRegressionSample{}, false, errors.New("sample input cannot be empty")
	}
	if s.Source == "" {
		s.Source = "manual"
	}
	hash := regressionInputHash(s.Input)
	var id int64
	var created time.Time
	err := d.QueryRowContext(ctx, `
INSERT INTO intercept_regression_samples
    (rule_id, label, tool_name, input, input_hash, note, source, created_by, redacted)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT DO NOTHING
RETURNING id, created_at`,
		s.RuleID, s.Label, s.ToolName, s.Input, hash,
		strings.TrimSpace(s.Note), s.Source, strings.TrimSpace(s.CreatedBy), s.Redacted).Scan(&id, &created)
	if err == nil {
		s.ID = id
		s.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		return s, true, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return InterceptRegressionSample{}, false, fmt.Errorf("create regression sample: %w", err)
	}
	existing, err := d.findInterceptRegressionSample(ctx, s.RuleID, s.Label, s.ToolName, hash)
	if err != nil {
		return InterceptRegressionSample{}, false, err
	}
	return existing, false, nil
}

func (d *DB) findInterceptRegressionSample(ctx context.Context, ruleID *int64, label, toolName, hash string) (InterceptRegressionSample, error) {
	row := d.QueryRowContext(ctx, `
SELECT id, rule_id, label, tool_name, input, note, source, created_by, redacted, created_at
FROM intercept_regression_samples
WHERE COALESCE(rule_id, 0) = COALESCE($1::bigint, 0) AND label = $2 AND tool_name = $3 AND input_hash = $4
LIMIT 1`, ruleID, label, toolName, hash)
	var s InterceptRegressionSample
	var created time.Time
	if err := row.Scan(&s.ID, &s.RuleID, &s.Label, &s.ToolName, &s.Input, &s.Note,
		&s.Source, &s.CreatedBy, &s.Redacted, &created); err != nil {
		return InterceptRegressionSample{}, fmt.Errorf("find regression sample: %w", err)
	}
	s.CreatedAt = created.UTC().Format(time.RFC3339Nano)
	return s, nil
}

// ListInterceptRegressionSamples returns newest-first samples. ruleID > 0
// returns samples for that rule plus global (rule_id IS NULL) samples.
func (d *DB) ListInterceptRegressionSamples(ruleID int64, label string, limit int) ([]InterceptRegressionSample, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	if label != "" && !ValidRegressionLabel(label) {
		return nil, errors.New("invalid regression sample label")
	}
	rows, err := d.QueryContext(context.Background(), `
SELECT id, rule_id, label, tool_name, input, note, source, created_by, redacted, created_at
FROM intercept_regression_samples
WHERE ($1::bigint = 0 OR rule_id = $1 OR rule_id IS NULL)
  AND ($2::text = '' OR label = $2)
ORDER BY created_at DESC, id DESC
LIMIT $3`, ruleID, label, limit)
	if err != nil {
		return nil, fmt.Errorf("list regression samples: %w", err)
	}
	defer rows.Close()
	out := make([]InterceptRegressionSample, 0, limit)
	for rows.Next() {
		var s InterceptRegressionSample
		var created time.Time
		if err := rows.Scan(&s.ID, &s.RuleID, &s.Label, &s.ToolName, &s.Input, &s.Note,
			&s.Source, &s.CreatedBy, &s.Redacted, &created); err != nil {
			return nil, err
		}
		s.CreatedAt = created.UTC().Format(time.RFC3339Nano)
		out = append(out, s)
	}
	return out, rows.Err()
}

// DeleteInterceptRegressionSample removes one sample and reports whether a row
// was actually deleted.
func (d *DB) DeleteInterceptRegressionSample(id int64) (bool, error) {
	result, err := d.ExecContext(context.Background(), `DELETE FROM intercept_regression_samples WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n > 0, err
}

// InterceptPendingSample is the minimal pending row needed to create a
// regression sample without trusting a client-supplied truncated preview.
type InterceptPendingSample struct {
	ToolName string
	Input    string
	RuleID   *int64
}

// LoadInterceptPendingSample reads the full stored tool input for a pending
// approval. Used only server-side when creating a regression sample.
func (d *DB) LoadInterceptPendingSample(id int64) (InterceptPendingSample, error) {
	var out InterceptPendingSample
	err := d.QueryRowContext(context.Background(), `
SELECT tool_name, tool_input::text, rule_id FROM intercept_pending WHERE id = $1`, id).
		Scan(&out.ToolName, &out.Input, &out.RuleID)
	if errors.Is(err, sql.ErrNoRows) {
		return out, sql.ErrNoRows
	}
	return out, err
}
