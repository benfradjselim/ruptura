package eventlog

import (
	"fmt"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
)

var t0 = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

type mem struct {
	groups map[string]Group
	losses map[string]Loss
	mark   time.Time
}

func newMem() *mem { return &mem{groups: map[string]Group{}, losses: map[string]Loss{}} }

func (m *mem) PutEventGroup(g Group) error         { m.groups[g.ID] = g; return nil }
func (m *mem) PutEventLoss(l Loss) error           { m.losses[l.Namespace+l.Minute.String()] = l; return nil }
func (m *mem) PutEventMark(t time.Time) error      { m.mark = t; return nil }
func (m *mem) EventMark() (time.Time, bool, error) { return m.mark, !m.mark.IsZero(), nil }

func ev(uid, ns, name, reason string, count int, last time.Time) discovery.WatchedEvent {
	return discovery.WatchedEvent{UID: uid, Event: discovery.Event{Kind: "Pod", Namespace: ns, Name: name, Type: "Warning", Reason: reason, Count: count, First: last, Last: last}}
}

// The wiring test: a known event stream gives exactly the known groups,
// counts and dates.
func TestGroupsRepeatsOfTheSameObjectAndReason(t *testing.T) {
	store := newMem()
	r := New(store, Limits{NewGroupsPerNamespaceMinute: 100}, t0)
	r.Observe(ev("u1", "shop", "api-1", "BackOff", 1, t0.Add(time.Minute)))
	r.Observe(ev("u1", "shop", "api-1", "BackOff", 4, t0.Add(2*time.Minute)))   // same Event, count grew by 3
	r.Observe(ev("u2", "shop", "api-1", "BackOff", 2, t0.Add(3*time.Minute)))   // another Event, same object and reason
	r.Observe(ev("u3", "shop", "api-1", "Unhealthy", 1, t0.Add(3*time.Minute))) // another reason: another group
	r.Flush(t0.Add(4 * time.Minute))
	if len(store.groups) != 2 {
		t.Fatalf("groups = %+v, want BackOff and Unhealthy", store.groups)
	}
	for _, g := range store.groups {
		if g.Reason == "BackOff" && (g.Count != 6 || !g.First.Equal(t0.Add(time.Minute)) || !g.Last.Equal(t0.Add(3*time.Minute))) {
			t.Fatalf("BackOff group = %+v, want 6 occurrences from minute 1 to 3", g)
		}
	}
	// A repeat after the gap opens a new group; the old one is closed.
	r.Observe(ev("u1", "shop", "api-1", "BackOff", 5, t0.Add(2*time.Hour)))
	r.Flush(t0.Add(2*time.Hour + time.Minute))
	backoffs := 0
	for _, g := range store.groups {
		if g.Reason == "BackOff" {
			backoffs++
		}
	}
	if backoffs != 2 {
		t.Fatalf("BackOff groups = %d, want 2 (closed and new)", backoffs)
	}
}

func TestAvalancheCapRecordsTheLoss(t *testing.T) {
	store := newMem()
	r := New(store, Limits{NewGroupsPerNamespaceMinute: 3}, t0)
	for i := 0; i < 10; i++ {
		r.Observe(ev(fmt.Sprint("u", i), "noisy", fmt.Sprint("pod-", i), "Failed", 1, t0.Add(10*time.Second)))
	}
	r.Observe(ev("q", "quiet", "db-0", "Killing", 1, t0.Add(10*time.Second)))
	r.Flush(t0.Add(time.Minute))
	noisy := 0
	for _, g := range store.groups {
		if g.Namespace == "noisy" {
			noisy++
		}
	}
	if noisy != 3 || len(store.groups) != 4 {
		t.Fatalf("groups = %d noisy of %d, want 3 noisy and the quiet one", noisy, len(store.groups))
	}
	if len(store.losses) != 1 {
		t.Fatalf("losses = %+v, want one record for noisy", store.losses)
	}
	for _, l := range store.losses {
		if l.Namespace != "noisy" || l.Dropped != 7 {
			t.Fatalf("loss = %+v, want 7 dropped in noisy", l)
		}
	}
	if s := r.Stats(); s.Dropped != 7 || s.Groups != 4 {
		t.Fatalf("stats = %+v", s)
	}
}

func TestRestartSkipsEventsAlreadyRecorded(t *testing.T) {
	store := newMem()
	store.mark = t0.Add(time.Hour)
	r := New(store, Limits{NewGroupsPerNamespaceMinute: 100}, t0.Add(2*time.Hour))
	r.Observe(ev("old", "shop", "api-1", "BackOff", 9, t0.Add(30*time.Minute))) // before the mark: recorded already
	r.Observe(ev("new", "shop", "api-2", "BackOff", 3, t0.Add(90*time.Minute))) // began after it: all 3 are new
	r.Flush(t0.Add(2 * time.Hour))
	if len(store.groups) != 1 {
		t.Fatalf("groups = %+v, want only the event after the mark", store.groups)
	}
	for _, g := range store.groups {
		if g.Name != "api-2" || g.Count != 3 {
			t.Fatalf("group = %+v, want api-2 with its 3 occurrences", g)
		}
	}
	if !store.mark.Equal(t0.Add(90 * time.Minute)) {
		t.Fatalf("mark = %v, want the latest event recorded", store.mark)
	}
}

func TestLiveEventsOlderThanTheLatestAreKept(t *testing.T) {
	store := newMem()
	r := New(store, Limits{NewGroupsPerNamespaceMinute: 100}, t0)
	r.Observe(ev("a", "shop", "api-1", "BackOff", 1, t0.Add(5*time.Minute)))
	r.Flush(t0.Add(5 * time.Minute))
	r.Observe(ev("b", "shop", "db-0", "Killing", 1, t0.Add(4*time.Minute))) // arrives late, older than the latest
	r.Flush(t0.Add(6 * time.Minute))
	if len(store.groups) != 2 {
		t.Fatalf("groups = %d, want the late event kept", len(store.groups))
	}
}

func TestCapHoldsForTheWholeMinute(t *testing.T) {
	store := newMem()
	r := New(store, Limits{NewGroupsPerNamespaceMinute: 2}, t0)
	r.Observe(ev("1", "ns", "p1", "Failed", 1, t0.Add(5*time.Second)))
	r.Observe(ev("2", "ns", "p2", "Failed", 1, t0.Add(10*time.Second)))
	r.Flush(t0.Add(30 * time.Second)) // a flush inside the minute must not reset the cap
	r.Observe(ev("3", "ns", "p3", "Failed", 1, t0.Add(40*time.Second)))
	r.Flush(t0.Add(70 * time.Second))
	if len(store.groups) != 2 || r.Stats().Dropped != 1 {
		t.Fatalf("groups %d dropped %d, want 2 and 1", len(store.groups), r.Stats().Dropped)
	}
}
