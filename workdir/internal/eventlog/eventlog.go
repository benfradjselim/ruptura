// Package eventlog records every Kubernetes Event of the cluster as it
// happens, so the Events around a failure are still there days later, beyond
// the Event TTL of the API server. Repeats of the same object and reason are
// grouped into one record with a count, a first and a last time; an
// avalanche of new events in a namespace is capped, and what the cap drops is
// counted in a loss record instead of being silently lost.
package eventlog

import (
	"crypto/sha1"
	"encoding/hex"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
)

// groupGap is how long a group may go without a repeat before it is closed; a
// later repeat opens a new group.
const groupGap = time.Hour

// Group is the repeats of one object and reason.
type Group struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Namespace string    `json:"namespace,omitempty"`
	Name      string    `json:"name"`
	Type      string    `json:"type"`
	Reason    string    `json:"reason"`
	Message   string    `json:"message"` // the last message
	Count     int       `json:"count"`
	First     time.Time `json:"first"`
	Last      time.Time `json:"last"`
}

// Loss counts the new events of one namespace that the cap dropped in one minute.
type Loss struct {
	Namespace string    `json:"namespace"`
	Minute    time.Time `json:"minute"`
	Dropped   int       `json:"dropped"`
}

// Store persists groups, losses and the time of the latest event recorded.
type Store interface {
	PutEventGroup(Group) error
	PutEventLoss(Loss) error
	PutEventMark(time.Time) error
	EventMark() (time.Time, bool, error)
}

// Limits bounds what the recorder accepts.
type Limits struct {
	// NewGroupsPerNamespaceMinute caps the new groups of one namespace in one
	// minute. Repeats of an existing group are never capped: they only count.
	NewGroupsPerNamespaceMinute int
}

// Stats are what the recorder did since it started.
type Stats struct {
	Since      time.Time `json:"since"`
	Events     int       `json:"events"`     // events observed
	Groups     int       `json:"groups"`     // groups opened
	Writes     int       `json:"writes"`     // records written
	Dropped    int       `json:"dropped"`    // events dropped by the cap
	Skipped    int       `json:"skipped"`    // events older than the restart mark
	StoreFails int       `json:"storeFails"` // records that could not be written
}

type group struct {
	Group
	dirty bool
}

// Recorder groups events and writes them in batches. It is safe for concurrent use.
type Recorder struct {
	mu         sync.Mutex
	store      Store
	limits     Limits
	mark       time.Time         // fixed at start: events at or before it were recorded before a restart
	latest     time.Time         // latest event recorded, stored for the next restart
	groups     map[string]*group // object and reason -> open group
	counts     map[string]int    // Event UID -> last count seen
	uidKey     map[string]string // Event UID -> its group key
	opened     map[string]int    // namespace and minute -> new groups
	slotMinute map[string]time.Time
	stored     time.Time        // mark last written
	losses     map[string]*Loss // namespace and minute -> dropped
	stats      Stats
}

// New returns a recorder; events at or before the stored mark are skipped,
// because they were recorded before a restart.
func New(store Store, limits Limits, now time.Time) *Recorder {
	r := &Recorder{store: store, limits: limits, groups: map[string]*group{}, counts: map[string]int{},
		uidKey: map[string]string{}, opened: map[string]int{}, slotMinute: map[string]time.Time{}, losses: map[string]*Loss{}, stats: Stats{Since: now}}
	if mark, ok, err := store.EventMark(); err == nil && ok {
		r.mark, r.latest, r.stored = mark, mark, mark
	}
	return r
}

func groupKey(e discovery.WatchedEvent) string {
	return e.Kind + "\x00" + e.Namespace + "\x00" + e.Name + "\x00" + e.Type + "\x00" + e.Reason
}

// Observe takes one listed or watched Event. Its new occurrences are the rise
// of its count since the last sight of the same Event. At a first sight the
// whole count is new, except for an Event that began before the restart mark:
// part of it was recorded before the restart, so it counts once.
func (r *Recorder) Observe(e discovery.WatchedEvent) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stats.Events++
	if !r.mark.IsZero() && !e.Last.After(r.mark) {
		r.stats.Skipped++
		return
	}
	added := 1
	if prev, seen := r.counts[e.UID]; seen {
		added = e.Count - prev
		if added <= 0 {
			return
		}
	} else if !r.mark.IsZero() && !e.First.After(r.mark) {
		added = 1
	} else {
		added = e.Count
	}
	r.counts[e.UID] = e.Count
	key := groupKey(e)
	r.uidKey[e.UID] = key
	if g, ok := r.groups[key]; ok && e.Last.Sub(g.Last) <= groupGap {
		g.Count += added
		if e.Last.After(g.Last) {
			g.Last, g.Message = e.Last, e.Message
		}
		g.dirty = true
		r.advance(e.Last)
		return
	}
	minute := e.Last.Truncate(time.Minute)
	slot := e.Namespace + "\x00" + minute.String()
	if r.limits.NewGroupsPerNamespaceMinute > 0 && r.opened[slot] >= r.limits.NewGroupsPerNamespaceMinute {
		l, ok := r.losses[slot]
		if !ok {
			l = &Loss{Namespace: e.Namespace, Minute: minute}
			r.losses[slot] = l
		}
		l.Dropped += added
		r.stats.Dropped += added
		delete(r.counts, e.UID)
		return
	}
	r.opened[slot]++
	r.slotMinute[slot] = minute
	if old, ok := r.groups[key]; ok {
		r.write(old) // closed by the gap: its final state
	}
	sum := sha1.Sum([]byte(key + "\x00" + e.First.UTC().Format(time.RFC3339Nano) + "\x00" + e.Last.UTC().Format(time.RFC3339Nano)))
	first := e.First
	if first.IsZero() || first.After(e.Last) {
		first = e.Last
	}
	r.groups[key] = &group{Group: Group{ID: hex.EncodeToString(sum[:8]), Kind: e.Kind, Namespace: e.Namespace, Name: e.Name,
		Type: e.Type, Reason: e.Reason, Message: e.Message, Count: added, First: first, Last: e.Last}, dirty: true}
	r.stats.Groups++
	r.advance(e.Last)
}

func (r *Recorder) advance(t time.Time) {
	if t.After(r.latest) {
		r.latest = t
	}
}

// Flush writes the groups changed since the last flush and the losses,
// closes groups quiet for groupGap, and stores the restart mark.
func (r *Recorder) Flush(now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for key, g := range r.groups {
		if g.dirty {
			r.write(g)
		}
		if now.Sub(g.Last) > groupGap {
			delete(r.groups, key)
		}
	}
	for uid, key := range r.uidKey {
		if _, open := r.groups[key]; !open {
			delete(r.uidKey, uid)
			delete(r.counts, uid)
		}
	}
	for slot, l := range r.losses {
		if err := r.store.PutEventLoss(*l); err != nil {
			r.stats.StoreFails++
			continue
		}
		r.stats.Writes++
		delete(r.losses, slot)
	}
	current := now.Truncate(time.Minute)
	for slot, minute := range r.slotMinute {
		if minute.Before(current) {
			delete(r.opened, slot)
			delete(r.slotMinute, slot)
		}
	}
	if r.latest.After(r.stored) {
		if err := r.store.PutEventMark(r.latest); err == nil {
			r.stored = r.latest
		}
	}
}

func (r *Recorder) write(g *group) {
	if err := r.store.PutEventGroup(g.Group); err != nil {
		r.stats.StoreFails++
		return
	}
	g.dirty = false
	r.stats.Writes++
}

// Stats returns what the recorder did since it started.
func (r *Recorder) Stats() Stats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}
