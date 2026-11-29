package api

import (
	"net/http"

	"github.com/benfradjselim/ruptura/internal/eventlog"
)

// EventLogStats is what the event recorder did and what it stores.
type EventLogStats struct {
	Recorder              eventlog.Stats `json:"recorder"`
	StoredGroups          int            `json:"storedGroups"`
	StoredGroupBytes      int            `json:"storedGroupBytes"`
	StoredLosses          int            `json:"storedLosses"`
	StoredLossBytes       int            `json:"storedLossBytes"`
	CapPerNamespaceMinute int            `json:"capPerNamespaceMinute"`
	RetentionDays         int            `json:"retentionDays"`
}

// EventLogStatser gives the event log statistics.
type EventLogStatser interface {
	EventLogStats() (EventLogStats, error)
}

// SetEventLog sets where the event log statistics come from.
func (h *Handlers) SetEventLog(s EventLogStatser) { h.eventLog = s }

// handleEventLog returns the event recorder's statistics and stored volume.
// GET /api/v2/eventlog
func (h *Handlers) handleEventLog(w http.ResponseWriter, _ *http.Request) {
	if h.eventLog == nil {
		writeError(w, http.StatusServiceUnavailable, "the event log is not running")
		return
	}
	stats, err := h.eventLog.EventLogStats()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "event log statistics could not be read")
		return
	}
	writeJSON(w, http.StatusOK, stats)
}
