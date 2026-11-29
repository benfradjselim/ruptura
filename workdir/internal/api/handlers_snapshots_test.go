package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/internal/telemetry"
)

func TestHandleSnapshots(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	if err := store.PutSnapshot(storage.SnapshotMeta{ID: "s1", Trigger: "failure", Category: snapshot.CategoryDetectOnly, Target: "shop/api-1/api", At: now.Add(-time.Hour)}, snapshot.Snapshot{ID: "s1", Families: map[string]snapshot.Family{}}); err != nil {
		t.Fatal(err)
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	get := func(path string) *httptest.ResponseRecorder {
		req, _ := http.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w
	}
	var list snapshotsResponse
	if w := get("/api/v2/snapshots"); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &list) != nil || len(list.Snapshots) != 1 || list.Snapshots[0].RawBytes == 0 || list.Snapshots[0].Category != snapshot.CategoryDetectOnly {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	if w := get("/api/v2/snapshots/s1"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"id":"s1"`) {
		t.Fatalf("get: %d %s", w.Code, w.Body.String())
	}
	if w := get("/api/v2/snapshots/none"); w.Code != http.StatusNotFound {
		t.Fatalf("missing: %d", w.Code)
	}
}
