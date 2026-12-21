package server

import "net/http"

func (s *Server) interceptReport(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	days := atoiDefault(r.URL.Query().Get("days"), 7)
	if days < 1 {
		days = 1
	}
	if days > 90 {
		days = 90
	}
	report, err := pg.GetInterceptReport(days)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, report)
}
