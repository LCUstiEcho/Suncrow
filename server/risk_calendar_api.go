package server

import (
	"net/http"
	"strconv"
	"time"
)

// riskCalendar returns one month of daily aggregates plus the selected day's
// CVE intel and internal findings. month is YYYY-MM and day is YYYY-MM-DD.
func (s *Server) riskCalendar(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	q := r.URL.Query()
	companyID, _ := strconv.ParseInt(q.Get("company_id"), 10, 64)

	now := time.Now().UTC()
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	if raw := q.Get("month"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01", raw, time.UTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "month must be YYYY-MM")
			return
		}
		month = parsed
	}
	day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if raw := q.Get("day"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01-02", raw, time.UTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "day must be YYYY-MM-DD")
			return
		}
		day = parsed
	}

	resp, err := pg.RiskCalendar().Calendar(r.Context(), companyID, month, day)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

// syncRiskCalendarNow queues one manual intelligence refresh. A sync can take
// minutes (NVD paging), so the request returns immediately and the page keeps
// polling the sync state.
func (s *Server) syncRiskCalendarNow(w http.ResponseWriter, r *http.Request) {
	pg := s.m.PG()
	if pg == nil {
		writeErr(w, http.StatusServiceUnavailable, "postgres is not configured")
		return
	}
	started := s.queueRiskIntelSync()
	at, msg, err := pg.RiskCalendar().SyncState(r.Context(), "risk-intel")
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	resp := map[string]any{
		"started":      started,
		"last_sync_at": "",
		"last_error":   msg,
	}
	if !at.IsZero() {
		resp["last_sync_at"] = at.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusAccepted, resp)
}
