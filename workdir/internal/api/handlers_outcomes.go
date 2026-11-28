package api

import (
	"net/http"
	"time"

	"github.com/benfradjselim/ruptura/internal/outcomes"
)

// outcomesDefaultWindow is the period returned when the request names none.
const outcomesDefaultWindow = 7 * 24 * time.Hour

type outcomesResponse struct {
	Since   time.Time        `json:"since"`
	Summary outcomes.Summary `json:"summary"`
	Alerts  []outcomes.Alert `json:"alerts"`
}

// handleOutcomes returns the alerts shown since a time, each with its outcome,
// and their summary against the failure journal.
// GET /api/v2/outcomes?since=RFC3339
func (h *Handlers) handleOutcomes(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	now := time.Now()
	since := now.Add(-outcomesDefaultWindow)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be an RFC3339 time, such as 2026-11-28T10:00:00Z")
			return
		}
		since = parsed
	}
	alerts, err := h.store.ListAlerts(since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "alerts could not be read")
		return
	}
	failures, err := h.store.ListJournal(since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "journal could not be read")
		return
	}
	writeJSON(w, http.StatusOK, outcomesResponse{Since: since.UTC(), Summary: outcomes.Summarize(alerts, failures, since, now), Alerts: alerts})
}
