package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/internal/telemetry"
)

func TestFeedbackEndpoint(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	if err := store.PutAlert(outcomes.Alert{ID: "a", Target: "shop/Deployment/api", Mode: "saturation", Kind: outcomes.KindPredicted,
		FirstSeen: now.Add(-time.Hour), Outcome: outcomes.OutcomeFalsePositive}); err != nil {
		t.Fatal(err)
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}

	for _, tc := range []struct {
		name, path, body string
		want             int
	}{
		{"unknown alert", "/api/v2/outcomes/nope/feedback", `{"verdict":"confirm"}`, http.StatusNotFound},
		{"bad verdict", "/api/v2/outcomes/a/feedback", `{"verdict":"maybe"}`, http.StatusBadRequest},
		{"bad json", "/api/v2/outcomes/a/feedback", `{`, http.StatusBadRequest},
		{"reject", "/api/v2/outcomes/a/feedback", `{"verdict":"reject","reason":"planned load test"}`, http.StatusOK},
	} {
		if w := call("POST", tc.path, tc.body); w.Code != tc.want {
			t.Errorf("%s: status %d, want %d: %s", tc.name, w.Code, tc.want, w.Body.String())
		}
	}

	w := call("GET", "/api/v2/outcomes/a/feedback", "")
	var f outcomes.Feedback
	if err := json.Unmarshal(w.Body.Bytes(), &f); err != nil || w.Code != http.StatusOK {
		t.Fatalf("get: status %d: %s", w.Code, w.Body.String())
	}
	if f.Verdict != outcomes.VerdictReject || f.Reason != "planned load test" || f.Source != outcomes.FeedbackSourceAPI || f.At.IsZero() {
		t.Fatalf("feedback = %+v", f)
	}
	if w := call("GET", "/api/v2/outcomes/nope/feedback", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get unknown: status %d", w.Code)
	}

	w = call("GET", "/api/v2/outcomes", "")
	var resp outcomesResponse
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || w.Code != http.StatusOK {
		t.Fatalf("outcomes: status %d: %s", w.Code, w.Body.String())
	}
	if resp.Summary.Rejected != 1 || resp.Summary.Confirmed != 0 || len(resp.Feedback) != 1 || resp.Feedback[0].AlertID != "a" {
		t.Fatalf("outcomes = %+v", resp)
	}
}

// Feedback on an alert keeps its snapshots out of reach of the size cap.
func TestFeedbackMarksSnapshots(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	if err := store.PutAlert(outcomes.Alert{ID: "a", Target: "shop/Deployment/api", FirstSeen: now}); err != nil {
		t.Fatal(err)
	}
	if err := putTestSnapshot(store, "s1", "a", now); err != nil {
		t.Fatal(err)
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	req, _ := http.NewRequest("POST", "/api/v2/outcomes/a/feedback", strings.NewReader(`{"verdict":"confirm"}`))
	req.Header.Set("Authorization", "Bearer test-key")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d: %s", w.Code, w.Body.String())
	}
	metas, err := store.ListSnapshots(time.Time{})
	if err != nil || len(metas) != 1 || !metas[0].Feedback {
		t.Fatalf("snapshots = %+v, %v", metas, err)
	}
}

func putTestSnapshot(store *storage.Store, id, triggerID string, at time.Time) error {
	snap := snapshot.Snapshot{ID: id, Schema: 1, Families: map[string]snapshot.Family{}}
	return store.PutSnapshot(storage.SnapshotMeta{ID: id, Trigger: "alert", TriggerID: triggerID, Category: snapshot.CategoryUnscorable, At: at}, snap)
}
