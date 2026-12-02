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
	// Feedback holds the verdicts given on these alerts.
	Feedback []outcomes.Feedback `json:"feedback"`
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
	feedback, err := h.store.ListFeedback()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "feedback could not be read")
		return
	}
	shown := make(map[string]bool, len(alerts))
	for _, a := range alerts {
		shown[a.ID] = true
	}
	given := []outcomes.Feedback{}
	for _, f := range feedback {
		if shown[f.AlertID] {
			given = append(given, f)
		}
	}
	summary := outcomes.WithFeedback(outcomes.Summarize(alerts, failures, since, now), alerts, given, since, now)
	writeJSON(w, http.StatusOK, outcomesResponse{Since: since.UTC(), Summary: summary, Alerts: alerts, Feedback: given})
}

// OutcomeViews turns the items shown into the views the outcomes recorder
// observes: one per item, and one more for a forecast nested in a detected
// item, so a forecast shown beside a detection is recorded as an alert.
func OutcomeViews(failures []*FailureResult) []outcomes.View {
	views := make([]outcomes.View, 0, len(failures))
	for _, f := range failures {
		views = append(views, outcomes.View{Level: f.Level, Target: f.Target, Workload: f.Workload,
			Mode: f.FailureMode, Kind: f.Kind, ETASeconds: f.ETASeconds})
		if f.Forecast != nil {
			views = append(views, outcomes.View{Level: f.Level, Target: f.Target, Workload: f.Workload,
				Mode: f.Forecast.FailureMode, Kind: failureKindPredicted, ETASeconds: f.Forecast.ETASeconds})
		}
	}
	return views
}
