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

func TestTrackRecordFromJournal(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	_ = store.PutAlert(outcomes.Alert{ID: "a", Target: "shop/Deployment/api", Mode: "saturation", Kind: outcomes.KindPredicted,
		FirstSeen: now.Add(-time.Hour), Outcome: outcomes.OutcomeTruePositive, Failure: "oom", LeadSeconds: 600})
	for _, e := range []journal.Entry{
		{ID: "oom", Type: journal.TypeOOMKilled, Workload: "shop/Deployment/api", Start: now.Add(-50 * time.Minute)},
		{ID: "oom2", Type: journal.TypeOOMKilled, Workload: "shop/Deployment/db", Start: now.Add(-20 * time.Minute)},
		{ID: "crash1", Type: journal.TypeErrorExit, Workload: "demo/Deployment/crash-pay", Start: now.Add(-15 * time.Minute)},
		{ID: "crash2", Type: journal.TypeErrorExit, Workload: "demo/Deployment/crash-pay", Start: now.Add(-9 * time.Minute)},
	} {
		_ = store.PutJournal(e)
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	req, _ := http.NewRequest("GET", "/api/v2/track-record", nil)
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	var resp trackRecordResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.Source != "journal" || resp.Failures != 2 || resp.Warned != 1 || resp.DetectOnly != 2 || resp.MedianLeadSeconds != 600 {
		t.Fatalf("track record = %+v, want 2 predictable failures, 1 warned, 2 detect-only crashes out of the score", resp)
	}
}
