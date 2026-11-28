package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/telemetry"
)

func TestHandleOutcomes(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	if err := store.PutAlert(outcomes.Alert{ID: "a", Target: "shop/Deployment/api", Mode: "saturation", Kind: outcomes.KindPredicted,
		FirstSeen: now.Add(-time.Hour), Outcome: outcomes.OutcomeTruePositive, Failure: "f", LeadSeconds: 900}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutJournal(journal.Entry{ID: "f", Type: journal.TypeOOMKilled, Workload: "shop/Deployment/api", Start: now.Add(-45 * time.Minute)}); err != nil {
		t.Fatal(err)
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	req, _ := http.NewRequest("GET", "/api/v2/outcomes", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var resp outcomesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	if s := resp.Summary; s.TruePositives != 1 || s.PredictableFails != 1 || s.Missed != 0 || s.MedianLeadSeconds != 900 || len(resp.Alerts) != 1 {
		t.Fatalf("response = %+v", resp)
	}
}
