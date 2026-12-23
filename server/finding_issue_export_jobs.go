package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
)

type findingIssueExportParams struct {
	FilterQuery string `json:"filter_query,omitempty"`
}

// POST /api/export-jobs/finding-issues
func (s *Server) createFindingIssueExportJob(w http.ResponseWriter, r *http.Request) {
	if s.m.pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "database unavailable")
		return
	}
	var body struct {
		Format  string `json:"format"`
		Filters string `json:"filters"`
	}
	if !decodeProxyBody(w, r, &body) {
		return
	}
	switch body.Format {
	case "json", "md-single", "md-zip":
	default:
		writeErr(w, http.StatusBadRequest, "bad format")
		return
	}
	raw, err := json.Marshal(findingIssueExportParams{FilterQuery: body.Filters})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	job, err := s.m.pg.ExportJobs().CreateForOwner(r.Context(), "finding_issues", body.Format, raw, exportJobOwner(r))
	if err != nil {
		writeExportJobError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, job)
}

func findingIssueExportFilter(job *db.ExportJob) (db.FindingCaseListFilter, error) {
	var params findingIssueExportParams
	if err := json.Unmarshal(job.Params, &params); err != nil {
		return db.FindingCaseListFilter{}, err
	}
	var values url.Values
	if strings.TrimSpace(params.FilterQuery) != "" {
		v, err := url.ParseQuery(params.FilterQuery)
		if err != nil {
			return db.FindingCaseListFilter{}, err
		}
		values = v
	} else {
		values = url.Values{}
	}
	return findingCaseListFilterFromQuery(values), nil
}

func (s *Server) buildFindingIssuesExport(ctx context.Context, job *db.ExportJob) ([]byte, string, string, error) {
	filter, err := findingIssueExportFilter(job)
	if err != nil {
		return nil, "", "", err
	}
	items, err := s.m.pg.ListFindingCasesForExport(filter, 2000)
	if err != nil {
		return nil, "", "", err
	}
	select {
	case <-ctx.Done():
		return nil, "", "", ctx.Err()
	default:
	}
	now := time.Now().UTC()
	stamp := now.Format("20060102-150405")
	switch job.Format {
	case "json":
		observations := 0
		for _, c := range items {
			observations += len(c.Members)
		}
		payload := map[string]any{
			"exported_at":       now.Format(time.RFC3339),
			"scope":             "issue",
			"issue_count":       len(items),
			"observation_count": observations,
			"items":             items,
		}
		raw, err := json.MarshalIndent(payload, "", "  ")
		return raw, "suncrow-issues-" + stamp + ".json", "application/json; charset=utf-8", err
	case "md-single":
		var b strings.Builder
		fmt.Fprintf(&b, "# Suncrow issues export\n\nExported at %s · %d issues · %d observations\n\n", now.Format(time.RFC3339), len(items), countIssueObservations(items))
		for _, c := range items {
			b.WriteString(findingIssueMarkdown(c))
			b.WriteString("\n---\n\n")
		}
		return []byte(b.String()), "suncrow-issues-" + stamp + ".md", "text/markdown; charset=utf-8", nil
	case "md-zip":
		var buf bytes.Buffer
		zw := zip.NewWriter(&buf)
		index := &strings.Builder{}
		fmt.Fprintf(index, "# Suncrow issues export\n\nExported at %s · %d issues\n\n", now.Format(time.RFC3339), len(items))
		for _, c := range items {
			name := fmt.Sprintf("issues/issue-%d.md", c.ID)
			f, err := zw.Create(name)
			if err != nil {
				return nil, "", "", err
			}
			if _, err := f.Write([]byte(findingIssueMarkdown(c))); err != nil {
				return nil, "", "", err
			}
			fmt.Fprintf(index, "- [Issue #%d %s](%s) — %s · %d members · report v%d\n", c.ID, c.Title, name, c.Severity, len(c.Members), c.ReportVersion)
		}
		if f, err := zw.Create("index.md"); err != nil {
			return nil, "", "", err
		} else if _, err := f.Write([]byte(index.String())); err != nil {
			return nil, "", "", err
		}
		if err := zw.Close(); err != nil {
			return nil, "", "", err
		}
		return buf.Bytes(), "suncrow-issues-" + stamp + ".zip", "application/zip", nil
	default:
		return nil, "", "", fmt.Errorf("unsupported export format %q", job.Format)
	}
}

func countIssueObservations(items []*db.FindingCase) int {
	n := 0
	for _, c := range items {
		n += len(c.Members)
	}
	return n
}

func findingIssueMarkdown(c *db.FindingCase) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Issue #%d: %s\n\n", c.ID, strings.TrimSpace(c.Title))
	fmt.Fprintf(&b, "- Severity: %s (%s)\n", c.Severity, c.SeverityMode)
	fmt.Fprintf(&b, "- Group kind: %s · State: %s\n", c.GroupKind, c.State)
	fmt.Fprintf(&b, "- Report: version %d · mode %s", c.ReportVersion, c.ReportMode)
	if c.ReportDirty {
		b.WriteString(" · **outdated**")
	}
	b.WriteString("\n")
	if c.ReportSourceDigest != "" {
		digest := c.ReportSourceDigest
		if len(digest) > 16 {
			digest = digest[:16]
		}
		fmt.Fprintf(&b, "- Source digest: `%s`\n", digest)
	}
	fmt.Fprintf(&b, "- Members: %d\n\n", len(c.Members))
	report := strings.TrimSpace(c.Report)
	if report == "" {
		report = "_No summary report has been generated for this issue yet._"
	}
	b.WriteString("## Summary report\n\n")
	b.WriteString(report)
	b.WriteString("\n\n## Member index\n\n| Finding | Name | Severity | Status | Verification |\n| --- | --- | --- | --- | --- |\n")
	for _, m := range c.Members {
		name := strings.ReplaceAll(strings.TrimSpace(m.Name), "|", "\\|")
		if name == "" {
			name = m.VulnClass
		}
		fmt.Fprintf(&b, "| #%d | %s | %s | %s | %s |\n", m.FindingID, name, m.Severity, m.Status, m.VerificationStatus)
	}
	if len(c.Relations) > 0 {
		b.WriteString("\n## Relations\n\n")
		for _, r := range c.Relations {
			fmt.Fprintf(&b, "- #%d ↔ #%d · %s", r.FindingA, r.FindingB, r.RelationKind)
			if strings.TrimSpace(r.Rationale) != "" {
				fmt.Fprintf(&b, " · %s", strings.TrimSpace(r.Rationale))
			}
			b.WriteString("\n")
		}
	}
	b.WriteString("\n")
	return b.String()
}
