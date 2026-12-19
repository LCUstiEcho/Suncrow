package server

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/LCUstiEcho/suncrow/db"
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

	loc, err := riskCalendarLocation()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	now := time.Now().In(loc)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, loc)
	month := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	if raw := q.Get("month"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01", raw, time.UTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "month must be YYYY-MM")
			return
		}
		month = parsed
	}
	day := time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if raw := q.Get("day"); raw != "" {
		parsed, err := time.ParseInLocation("2006-01-02", raw, time.UTC)
		if err != nil {
			writeErr(w, http.StatusBadRequest, "day must be YYYY-MM-DD")
			return
		}
		day = parsed
	}

	eventLimit, err := riskCalendarPageParam(q.Get("event_limit"), 40)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "event_limit must be between 1 and 100")
		return
	}
	eventOffset, err := riskCalendarOffsetParam(q.Get("event_offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "event_offset must be a non-negative integer")
		return
	}
	findingLimit, err := riskCalendarPageParam(q.Get("finding_limit"), 20)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "finding_limit must be between 1 and 100")
		return
	}
	findingOffset, err := riskCalendarOffsetParam(q.Get("finding_offset"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "finding_offset must be a non-negative integer")
		return
	}
	resp, err := pg.RiskCalendar().CalendarV1(r.Context(), companyID, month, day, db.RiskCalendarOptions{
		Today: today, Loc: loc, Timezone: loc.String(), AsOf: now.Format(time.RFC3339),
		DueSoonDays: 7, EventLimit: eventLimit, EventOffset: eventOffset,
		FindingLimit: findingLimit, FindingOffset: findingOffset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func riskCalendarLocation() (*time.Location, error) {
	name := strings.TrimSpace(os.Getenv("SUNCROW_RISK_TIMEZONE"))
	if name == "" {
		return time.UTC, nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, fmt.Errorf("invalid SUNCROW_RISK_TIMEZONE %q: %w", name, err)
	}
	return loc, nil
}

func riskCalendarPageParam(raw string, fallback int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 1 || value > 100 {
		return 0, fmt.Errorf("invalid page size")
	}
	return value, nil
}

func riskCalendarOffsetParam(raw string) (int, error) {
	if raw == "" {
		return 0, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("invalid offset")
	}
	return value, nil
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
