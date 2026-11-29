package api

import (
	"net/http"
	"time"

	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/gorilla/mux"
)

// snapshotsDefaultWindow is the period listed when the request names none.
const snapshotsDefaultWindow = 24 * time.Hour

type snapshotsResponse struct {
	Since     time.Time              `json:"since"`
	Snapshots []storage.SnapshotMeta `json:"snapshots"`
}

// handleSnapshots lists the snapshots taken since a time, with their sizes
// and family statuses.
// GET /api/v2/snapshots?since=RFC3339
func (h *Handlers) handleSnapshots(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	since := time.Now().Add(-snapshotsDefaultWindow)
	if raw := r.URL.Query().Get("since"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			writeError(w, http.StatusBadRequest, "since must be an RFC3339 time, such as 2026-11-28T10:00:00Z")
			return
		}
		since = parsed
	}
	metas, err := h.store.ListSnapshots(since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshots could not be read")
		return
	}
	if metas == nil {
		metas = []storage.SnapshotMeta{}
	}
	writeJSON(w, http.StatusOK, snapshotsResponse{Since: since.UTC(), Snapshots: metas})
}

// handleSnapshot returns one snapshot in full.
// GET /api/v2/snapshots/{id}
func (h *Handlers) handleSnapshot(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	raw, ok, err := h.store.GetSnapshot(mux.Vars(r)["id"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, "snapshot could not be read")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no snapshot with this id")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(raw)
}
