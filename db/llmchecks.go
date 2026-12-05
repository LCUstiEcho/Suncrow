package db

import (
	"database/sql"
	"encoding/json"
	"time"
)

// LLMProviderCheckRecord is the last result stored for one LLM profile. Result
// is opaque to the database layer: server/llm_checks.go owns its JSON shape.
type LLMProviderCheckRecord struct {
	ProfileID int64           `json:"profile_id"`
	Result    json.RawMessage `json:"result"`
	CheckedAt time.Time       `json:"checked_at"`
}

// LoadLLMProviderChecks returns stored observations, optionally limited to the
// given profile ids. A nil/empty ids slice means every profile.
func (d *DB) LoadLLMProviderChecks(ids []int64) ([]LLMProviderCheckRecord, error) {
	var (
		rows *sql.Rows
		err  error
	)
	if len(ids) == 0 {
		rows, err = d.Query(`SELECT profile_id,result,checked_at
FROM llm_provider_checks ORDER BY profile_id`)
	} else {
		rows, err = d.Query(`SELECT profile_id,result,checked_at
FROM llm_provider_checks WHERE profile_id = ANY($1::bigint[]) ORDER BY profile_id`, ids)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []LLMProviderCheckRecord
	for rows.Next() {
		var r LLMProviderCheckRecord
		if err := rows.Scan(&r.ProfileID, &r.Result, &r.CheckedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// SaveLLMProviderCheck upserts one profile's latest observation.
func (d *DB) SaveLLMProviderCheck(profileID int64, result []byte) error {
	_, err := d.Exec(`
INSERT INTO llm_provider_checks(profile_id,result,checked_at)
VALUES ($1,$2::jsonb,now())
ON CONFLICT (profile_id) DO UPDATE SET
  result=EXCLUDED.result,
  checked_at=now()`, profileID, result)
	return err
}

// DeleteLLMProviderCheck drops a stale observation after a profile edit.
func (d *DB) DeleteLLMProviderCheck(profileID int64) error {
	_, err := d.Exec(`DELETE FROM llm_provider_checks WHERE profile_id=$1`, profileID)
	return err
}
