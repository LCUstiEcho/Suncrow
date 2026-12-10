package db

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/scan"
)

var (
	ErrScanContentNotFound = errors.New("scan content not found")
	ErrScanContentExists   = errors.New("scan content name already exists")
	ErrScanContentInvalid  = errors.New("scan content is invalid")
	ErrScanContentInUse    = errors.New("scan content is referenced")
)

// ScanContent is one operator-managed wordlist or single-file nuclei template.
// The body is deliberately excluded from list responses.
type ScanContent struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Name      string    `json:"name"`
	Filename  string    `json:"filename"`
	SHA256    string    `json:"sha256"`
	SizeBytes int64     `json:"size_bytes"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func validScanContentKind(kind string) bool {
	return kind == "wordlist" || kind == "nuclei_template"
}

// CreateScanContent stores immutable content. Re-using a name is rejected so a
// job that already references an id can never observe different bytes.
func (s *ScanStore) CreateScanContent(kind, name, filename, sha string, body []byte, createdBy string) (*ScanContent, error) {
	kind = strings.TrimSpace(kind)
	name = strings.TrimSpace(name)
	filename = strings.TrimSpace(filename)
	sha = strings.TrimSpace(sha)
	if !validScanContentKind(kind) {
		return nil, fmt.Errorf("%w: kind must be wordlist or nuclei_template", ErrScanContentInvalid)
	}
	if name == "" || len(name) > 160 {
		return nil, fmt.Errorf("%w: name is required and must be at most 160 bytes", ErrScanContentInvalid)
	}
	if filename == "" || len(filename) > 200 {
		return nil, fmt.Errorf("%w: filename is required and must be at most 200 bytes", ErrScanContentInvalid)
	}
	if len(body) == 0 || len(body) > scan.MaxScanContentBytes {
		return nil, fmt.Errorf("%w: file must be between 1 byte and %d bytes", ErrScanContentInvalid, scan.MaxScanContentBytes)
	}
	if len(sha) != 64 {
		return nil, fmt.Errorf("%w: sha256 must be 64 hex characters", ErrScanContentInvalid)
	}
	var out ScanContent
	err := s.db.QueryRow(`
INSERT INTO scan_content(kind, name, filename, sha256, size_bytes, body, created_by)
VALUES ($1,$2,$3,$4,$5,$6,$7)
ON CONFLICT (kind, name) DO NOTHING
RETURNING id, kind, name, filename, sha256, size_bytes, created_by, created_at`,
		kind, name, filename, sha, len(body), body, createdBy).
		Scan(&out.ID, &out.Kind, &out.Name, &out.Filename, &out.SHA256, &out.SizeBytes, &out.CreatedBy, &out.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrScanContentExists
	}
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ListScanContent returns metadata only. kind may be empty to list both kinds.
func (s *ScanStore) ListScanContent(kind string) ([]ScanContent, error) {
	kind = strings.TrimSpace(kind)
	rows, err := s.db.Query(`
SELECT id, kind, name, filename, sha256, size_bytes, created_by, created_at
FROM scan_content
WHERE ($1 = '' OR kind = $1)
ORDER BY kind, name`, kind)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ScanContent{}
	for rows.Next() {
		var item ScanContent
		if err := rows.Scan(&item.ID, &item.Kind, &item.Name, &item.Filename, &item.SHA256,
			&item.SizeBytes, &item.CreatedBy, &item.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// GetScanContent returns metadata and the immutable body.
func (s *ScanStore) GetScanContent(id int64) (*ScanContent, []byte, error) {
	var item ScanContent
	var body []byte
	err := s.db.QueryRow(`
SELECT id, kind, name, filename, sha256, size_bytes, created_by, created_at, body
FROM scan_content WHERE id=$1`, id).
		Scan(&item.ID, &item.Kind, &item.Name, &item.Filename, &item.SHA256,
			&item.SizeBytes, &item.CreatedBy, &item.CreatedAt, &body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrScanContentNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	return &item, body, nil
}

// ValidateProfileContentRefs checks that every content id named by a profile
// exists and matches the engine. It runs before a new profile version is
// inserted so a typo fails at save time, not on the first claimed work item.
func (s *ScanStore) ValidateProfileContentRefs(def scan.ProfileDefinition) error {
	for _, st := range def.Stages {
		wordlistID, templateIDs, err := scan.ContentRefs(st.Params)
		if err != nil {
			return fmt.Errorf("stage %q: %w", st.ID, err)
		}
		if wordlistID > 0 {
			kind, err := s.scanContentKind(wordlistID)
			if err != nil {
				return fmt.Errorf("stage %q: %w", st.ID, err)
			}
			if kind != "wordlist" {
				return fmt.Errorf("stage %q: %w: content %d is a %s, not a wordlist",
					st.ID, ErrScanContentInvalid, wordlistID, kind)
			}
		}
		for _, id := range templateIDs {
			kind, err := s.scanContentKind(id)
			if err != nil {
				return fmt.Errorf("stage %q: %w", st.ID, err)
			}
			if kind != "nuclei_template" {
				return fmt.Errorf("stage %q: %w: content %d is a %s, not a nuclei template",
					st.ID, ErrScanContentInvalid, id, kind)
			}
		}
	}
	return nil
}

func (s *ScanStore) scanContentKind(id int64) (string, error) {
	var kind string
	err := s.db.QueryRow(`SELECT kind FROM scan_content WHERE id=$1`, id).Scan(&kind)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: content %d does not exist", ErrScanContentInvalid, id)
	}
	if err != nil {
		return "", err
	}
	return kind, nil
}

// DeleteScanContent refuses to remove content that a workflow version or an
// active job still references. Finished jobs keep their results; re-uploading
// the same bytes under a new name is the way to change a file.
func (s *ScanStore) DeleteScanContent(id int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var kind string
	if err := tx.QueryRow(`SELECT kind FROM scan_content WHERE id=$1 FOR UPDATE`, id).Scan(&kind); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return ErrScanContentNotFound
		}
		return err
	}
	var profileFilter, workFilter []byte
	if kind == "wordlist" {
		profileFilter, _ = json.Marshal(map[string]any{
			"stages": []any{map[string]any{"params": map[string]any{scan.ParamWordlistContentID: id}}},
		})
		workFilter, _ = json.Marshal(map[string]any{scan.ParamWordlistContentID: id})
	} else {
		profileFilter, _ = json.Marshal(map[string]any{
			"stages": []any{map[string]any{"params": map[string]any{scan.ParamTemplateContentIDs: []int64{id}}}},
		})
		workFilter, _ = json.Marshal(map[string]any{scan.ParamTemplateContentIDs: []int64{id}})
	}
	var profiles, active int
	if err := tx.QueryRow(`SELECT count(*) FROM scan_profiles WHERE definition @> $1::jsonb`, profileFilter).
		Scan(&profiles); err != nil {
		return err
	}
	if err := tx.QueryRow(`
SELECT count(*)
FROM scan_work_items w
JOIN scan_jobs j ON j.id=w.job_id
WHERE j.status IN ('draft','queued','running','paused','cancelling')
  AND w.state IN ('pending','leased','running')
  AND w.params @> $1::jsonb`, workFilter).Scan(&active); err != nil {
		return err
	}
	if profiles > 0 || active > 0 {
		return fmt.Errorf("%w: %d workflow version(s) and %d active work item(s) reference it",
			ErrScanContentInUse, profiles, active)
	}
	res, err := tx.Exec(`DELETE FROM scan_content WHERE id=$1`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrScanContentNotFound
	}
	return tx.Commit()
}
