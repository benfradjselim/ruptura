package api

import (
	"net/http"
	"time"

	"github.com/benfradjselim/ruptura/internal/journal"
)

// journalDefaultWindow is the period returned when the request names none.
const journalDefaultWindow = 24 * time.Hour

type journalResponse struct {
	Since   time.Time       `json:"since"`
	Entries []journal.Entry `json:"entries"`
}

// handleJournal returns the failures the engine recorded, oldest first.
// GET /api/v2/journal?since=RFC3339&type=oom_killed
func (h *Handlers) handleJournal(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	since := time.Now().Add(-journalDefaultWindow)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be an RFC3339 time, such as 2026-11-28T10:00:00Z")
			return
		}
		since = parsed
	}
	entries, err := h.store.ListJournal(since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "journal could not be read")
		return
	}
	kept := make([]journal.Entry, 0, len(entries))
	for _, e := range entries {
		if t := r.URL.Query().Get("type"); t == "" || e.Type == t {
			kept = append(kept, e)
		}
	}
	writeJSON(w, http.StatusOK, journalResponse{Since: since.UTC(), Entries: kept})
}
