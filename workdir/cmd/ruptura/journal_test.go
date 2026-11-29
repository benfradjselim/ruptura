package main

import (
	"context"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/sources"
)

type journalMem struct{ entries map[string]journal.Entry }

func (m *journalMem) PutJournal(e journal.Entry) error { m.entries[e.ID] = e; return nil }

// The wiring test of the journal poll: the real catalog sources, fed a known
// sequence by a fake Prometheus, must give exactly the known entries.
func TestPollJournalCatalog(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var restarts, evicted sources.JournalSource
	for _, js := range catalog.Journal {
		switch js.Type {
		case "restarts":
			restarts = js
		case journal.TypeEvicted:
			evicted = js
		}
	}
	if restarts.Query == "" || evicted.Query == "" {
		t.Fatal("catalog lacks the restarts or evicted journal source")
	}
	mem := &journalMem{entries: map[string]journal.Entry{}}
	j := journal.New(mem)
	pod := map[string]string{"namespace": "shop", "pod": "api-1", "container": "api"}
	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	steps := []struct {
		restarts float64
		reason   string
		evicted  bool
	}{{2, "OOMKilled", false}, {3, "OOMKilled", false}, {3, "OOMKilled", true}, {3, "OOMKilled", true}, {4, "Error", false}}
	for i, s := range steps {
		withReason := map[string]string{"namespace": "shop", "pod": "api-1", "container": "api", "reason": s.reason}
		source := fakeVectors{
			restarts.Query:  {{Labels: pod, Value: s.restarts}},
			restarts.Reason: {{Labels: withReason, Value: 1}},
			evicted.Query:   {},
		}
		if s.evicted {
			source[evicted.Query] = []sources.Series{{Labels: map[string]string{"namespace": "shop", "pod": "api-1"}, Value: 1}}
		}
		pollJournal(context.Background(), source, []sources.JournalSource{restarts, evicted}, j, start.Add(time.Duration(i)*30*time.Second))
	}
	byType := map[string]int{}
	for _, e := range mem.entries {
		byType[e.Type]++
	}
	if byType[journal.TypeOOMKilled] != 1 || byType[journal.TypeErrorExit] != 1 || byType[journal.TypeEvicted] != 1 || len(mem.entries) != 3 {
		t.Fatalf("entries by type = %v, want 1 OOM kill, 1 error exit, 1 eviction", byType)
	}
}

func TestJournalCards(t *testing.T) {
	card := sources.Card{ID: "job", Kind: sources.CardDetected, Level: "workload", FailureMode: "job_failed", Target: []string{"namespace", "job_name"}, Value: "v"}
	objects := failuremodes.NewObjects()
	mem := &journalMem{entries: map[string]journal.Entry{}}
	j := journal.New(mem)
	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	var now time.Time
	for i := 0; i <= 6; i++ {
		now = start.Add(time.Duration(i) * 30 * time.Second)
		value := 0.0
		if i >= 2 && i <= 4 {
			value = 1
		}
		pollCards(context.Background(), fakeVectors{"v": {{Labels: map[string]string{"namespace": "batch", "job_name": "nightly"}, Value: value}}}, []sources.Card{card}, objects, now)
		journalCards(objects, []sources.Card{card}, j, now)
	}
	if len(mem.entries) != 1 {
		t.Fatalf("entries = %+v, want one job_failed episode", mem.entries)
	}
	// A job already failed when the engine starts is not a new failure.
	old := failuremodes.NewObjects()
	oldMem := &journalMem{entries: map[string]journal.Entry{}}
	oldJ := journal.New(oldMem)
	for i := 0; i <= 3; i++ {
		at := start.Add(time.Duration(i) * 30 * time.Second)
		pollCards(context.Background(), fakeVectors{"v": {{Labels: map[string]string{"namespace": "batch", "job_name": "old"}, Value: 1}}}, []sources.Card{card}, old, at)
		journalCards(old, []sources.Card{card}, oldJ, at)
	}
	if len(oldMem.entries) != 0 {
		t.Fatalf("pre-existing failure journaled: %+v", oldMem.entries)
	}
	for _, e := range mem.entries {
		if e.Type != "card:job_failed" || e.Target != "batch/nightly" || e.End == nil {
			t.Fatalf("entry = %+v, want a closed card:job_failed on batch/nightly", e)
		}
	}
}

func TestJournalCardsReached(t *testing.T) {
	card := sources.Card{ID: "fs", Kind: sources.CardPredicted, Level: "node", FailureMode: "node_filesystem_filling",
		Target: []string{"instance"}, Usage: "u", Capacity: "c", Horizon: time.Hour, Unit: "bytes"}
	objects := failuremodes.NewObjects()
	mem := &journalMem{entries: map[string]journal.Entry{}}
	j := journal.New(mem)
	start := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	for i := 0; i <= 4; i++ {
		now := start.Add(time.Duration(i) * 30 * time.Second)
		used := 90.0
		if i >= 3 {
			used = 100
		}
		pollCards(context.Background(), fakeVectors{"u": {{Labels: map[string]string{"instance": "n1"}, Value: used}}, "c": {{Labels: map[string]string{"instance": "n1"}, Value: 100}}}, []sources.Card{card}, objects, now)
		journalCards(objects, []sources.Card{card}, j, now)
	}
	if len(mem.entries) != 1 {
		t.Fatalf("entries = %+v, want one full:node_filesystem_filling", mem.entries)
	}
	for _, e := range mem.entries {
		if e.Type != "full:node_filesystem_filling" || e.Target != "n1" || e.End != nil {
			t.Fatalf("entry = %+v", e)
		}
	}
}

func TestJournalAnnouncesNewFailuresOnly(t *testing.T) {
	mem := &journalMem{entries: map[string]journal.Entry{}}
	j := journal.New(mem)
	var announced []string
	j.SetOnNew(func(e journal.Entry) { announced = append(announced, e.Type) })
	start := time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)
	j.Sync(journal.TypeEvicted, "pod", map[string]string{}, start)
	j.Sync(journal.TypeEvicted, "pod", map[string]string{"shop/a": "Evicted"}, start.Add(time.Minute))
	j.Sync(journal.TypeEvicted, "pod", map[string]string{}, start.Add(2*time.Minute)) // end: not announced
	j.ObserveCounter("restarts", "pod", "shop/a/a", 1, "OOMKilled", start)
	j.ObserveCounter("restarts", "pod", "shop/a/a", 2, "OOMKilled", start.Add(time.Minute))
	if len(announced) != 2 || announced[0] != journal.TypeEvicted || announced[1] != journal.TypeOOMKilled {
		t.Fatalf("announced = %v, want the eviction start and the OOM kill", announced)
	}
}
