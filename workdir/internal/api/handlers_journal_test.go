package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/telemetry"
)

func TestHandleJournal(t *testing.T) {
	store, cleanup := newTestStore(t)
	defer cleanup()
	now := time.Now().UTC()
	for _, e := range []journal.Entry{
		{ID: "old", Type: journal.TypeOOMKilled, Level: "pod", Target: "shop/a/a", Source: "restarts", Start: now.Add(-48 * time.Hour)},
		{ID: "oom", Type: journal.TypeOOMKilled, Level: "pod", Target: "shop/b/b", Source: "restarts", Start: now.Add(-time.Hour)},
		{ID: "ev", Type: journal.TypeEvicted, Level: "pod", Target: "shop/c", Source: "condition", Start: now.Add(-30 * time.Minute)},
	} {
		if err := store.PutJournal(e); err != nil {
			t.Fatal(err)
		}
	}
	router := New(store, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "test-key").NewRouter()
	get := func(query string) (int, journalResponse) {
		req, _ := http.NewRequest("GET", "/api/v2/journal"+query, nil)
		req.Header.Set("Authorization", "Bearer test-key")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		var resp journalResponse
		_ = json.Unmarshal(w.Body.Bytes(), &resp)
		return w.Code, resp
	}
	if code, resp := get(""); code != http.StatusOK || len(resp.Entries) != 2 {
		t.Fatalf("default window: %d %+v, want the 2 entries of the last 24 h", code, resp.Entries)
	}
	if _, resp := get("?type=oom_killed&since=" + now.Add(-72*time.Hour).Format(time.RFC3339)); len(resp.Entries) != 2 || resp.Entries[0].ID != "old" {
		t.Fatalf("by type since 72 h: %+v", resp.Entries)
	}
	if code, _ := get("?since=yesterday"); code != http.StatusBadRequest {
		t.Fatalf("bad since: %d", code)
	}
}
