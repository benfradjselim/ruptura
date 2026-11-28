package journal

import (
	"testing"
	"time"
)

var t0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

type memStore struct{ entries map[string]Entry }

func (m *memStore) PutJournal(e Entry) error {
	if m.entries == nil {
		m.entries = map[string]Entry{}
	}
	m.entries[e.ID] = e
	return nil
}

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

// The wiring test of the journal: a known sequence of restart counts and
// reasons must give exactly the known failures, typed by their reason.
func TestCounterRecordsEachRestartWithItsReason(t *testing.T) {
	store := &memStore{}
	j := New(store)
	pod := "shop/api-1/api"
	readings := []struct {
		count  float64
		reason string
	}{
		{3, "OOMKilled"}, // first sight: baseline, nothing recorded
		{3, "OOMKilled"},
		{4, "OOMKilled"}, // +1 OOM
		{4, "OOMKilled"},
		{6, "Error"}, // +2 restarts, last one an error exit
		{6, "Error"},
		{0, ""},          // pod replaced, counter reset: no failure
		{1, "OOMKilled"}, // +1 OOM on the new pod
	}
	for i, r := range readings {
		j.ObserveCounter("restarts", "pod", pod, r.count, r.reason, at(i))
	}
	got := map[string]int{}
	for _, e := range store.entries {
		got[e.Type]++
		if e.Target != pod || e.Level != "pod" || e.Source != "restarts" {
			t.Fatalf("entry = %+v", e)
		}
	}
	if got[TypeOOMKilled] != 2 || got[TypeErrorExit] != 2 || len(store.entries) != 4 {
		t.Fatalf("entries by type = %v, want 2 OOM kills and 2 error exits", got)
	}
}

func TestConditionEpisodeHasStartAndEnd(t *testing.T) {
	store := &memStore{}
	j := New(store)
	j.Sync(TypeEvicted, "pod", map[string]string{"shop/api-2": "Evicted"}, at(0)) // already active at first sight
	j.Sync(TypeEvicted, "pod", map[string]string{}, at(1))
	j.Sync(TypeEvicted, "pod", map[string]string{"shop/api-3": "Evicted"}, at(2))
	j.Sync(TypeEvicted, "pod", map[string]string{"shop/api-3": "Evicted"}, at(3))
	j.Sync(TypeEvicted, "pod", map[string]string{}, at(4))
	if len(store.entries) != 1 {
		t.Fatalf("entries = %+v, want one episode (the one active at first sight is not new)", store.entries)
	}
	for _, e := range store.entries {
		if e.Target != "shop/api-3" || !e.Start.Equal(at(2)) || e.End == nil || !e.End.Equal(at(4)) || e.Cause != "Evicted" {
			t.Fatalf("episode = %+v, want shop/api-3 from minute 2 to 4", e)
		}
	}
}

func TestReasonTypes(t *testing.T) {
	for reason, want := range map[string]string{"OOMKilled": TypeOOMKilled, "Error": TypeErrorExit, "ContainerCannotRun": TypeErrorExit, "": TypeRestart, "Completed": TypeRestart} {
		if got := restartType(reason); got != want {
			t.Errorf("restartType(%q) = %s, want %s", reason, got, want)
		}
	}
}

func TestPruneForgetsGoneTargets(t *testing.T) {
	j := New(&memStore{})
	j.ObserveCounter("restarts", "pod", "a", 1, "", at(0))
	j.Prune(at(30))
	if len(j.counters) != 0 {
		t.Fatalf("counters kept: %v", j.counters)
	}
}

func TestOwnerNamesTheWorkload(t *testing.T) {
	store := &memStore{}
	j := New(store)
	j.SetOwner(func(level, target string) string {
		if level == "pod" && target == "shop/api-1/api" {
			return "shop/Deployment/api"
		}
		return ""
	})
	j.ObserveCounter("restarts", "pod", "shop/api-1/api", 1, "OOMKilled", at(0))
	j.ObserveCounter("restarts", "pod", "shop/api-1/api", 2, "OOMKilled", at(1))
	for _, e := range store.entries {
		if e.Workload != "shop/Deployment/api" {
			t.Fatalf("entry workload = %q", e.Workload)
		}
	}
	if len(store.entries) != 1 {
		t.Fatalf("entries = %d", len(store.entries))
	}
}
