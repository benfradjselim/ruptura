package api

import (
	"net/http"

	"github.com/benfradjselim/ruptura/internal/families"
)

// FamiliesProvider gives the signal families found and the cards skipped.
type FamiliesProvider interface {
	Snapshot() (families.Inventory, []string)
}

// SetFamilies sets where the signal families come from.
func (h *Handlers) SetFamilies(p FamiliesProvider) { h.families = p }

type familiesResponse struct {
	Known        bool              `json:"known"`
	Families     []families.Status `json:"families"`
	SkippedCards []string          `json:"skippedCards"`
}

// handleFamilies returns the signal families the cluster has and the cards
// left out because a family they need is absent.
// GET /api/v2/families
func (h *Handlers) handleFamilies(w http.ResponseWriter, _ *http.Request) {
	resp := familiesResponse{Families: []families.Status{}, SkippedCards: []string{}}
	if h.families != nil {
		inv, skipped := h.families.Snapshot()
		resp.Known = inv.Known()
		if inv.Families != nil {
			resp.Families = inv.Families
		}
		if skipped != nil {
			resp.SkippedCards = skipped
		}
	}
	writeJSON(w, http.StatusOK, resp)
}
