package api

import (
	"encoding/json"
	"log"
	"net/http"
	"time"

	"github.com/gorilla/mux"

	"github.com/benfradjselim/ruptura/internal/outcomes"
)

// feedbackBodyLimit bounds the request body: a verdict and a short reason.
const feedbackBodyLimit = 4096

type feedbackRequest struct {
	Verdict string `json:"verdict"`
	Reason  string `json:"reason"`
}

// alertExists reports whether an alert with this id was recorded.
func (h *Handlers) alertExists(id string) (bool, error) {
	alerts, err := h.store.ListAlerts(time.Time{})
	if err != nil {
		return false, err
	}
	for _, a := range alerts {
		if a.ID == id {
			return true, nil
		}
	}
	return false, nil
}

// handlePostFeedback stores a person's verdict on an alert and keeps the
// alert's snapshots out of reach of the size cap.
// POST /api/v2/outcomes/{id}/feedback {"verdict":"confirm"|"reject","reason":"..."}
func (h *Handlers) handlePostFeedback(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	id := mux.Vars(r)["id"]
	var req feedbackRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, feedbackBodyLimit)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "body must be JSON such as {\"verdict\":\"confirm\",\"reason\":\"...\"}")
		return
	}
	f := outcomes.Feedback{AlertID: id, Verdict: req.Verdict, Reason: req.Reason, Source: outcomes.FeedbackSourceAPI, At: time.Now().UTC()}
	if err := f.Validate(); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	exists, err := h.alertExists(id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "alerts could not be read")
		return
	}
	if !exists {
		writeError(w, http.StatusNotFound, "no alert with this id")
		return
	}
	if err := h.store.PutFeedback(f); err != nil {
		writeError(w, http.StatusInternalServerError, "feedback could not be stored")
		return
	}
	if _, err := h.store.MarkSnapshotFeedback(id); err != nil {
		// The verdict is stored; snapshots written later are kept by PutSnapshot.
		log.Printf("[WARN] feedback on alert %s: snapshots could not be kept: %v", id, err)
	}
	writeJSON(w, http.StatusOK, f)
}

// handleGetFeedback returns the verdict given on an alert.
// GET /api/v2/outcomes/{id}/feedback
func (h *Handlers) handleGetFeedback(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		writeError(w, http.StatusServiceUnavailable, "storage is not available")
		return
	}
	f, ok, err := h.store.GetFeedback(mux.Vars(r)["id"])
	if err != nil {
		writeError(w, http.StatusInternalServerError, "feedback could not be read")
		return
	}
	if !ok {
		writeError(w, http.StatusNotFound, "no feedback on this alert")
		return
	}
	writeJSON(w, http.StatusOK, f)
}
