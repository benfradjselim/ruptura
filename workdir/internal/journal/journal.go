// Package journal keeps the engine's own record of failures, by type, as they
// happen: restarts with their cause, evictions, crash loops, full volumes and
// every detected card. It does not depend on Prometheus retention or the TTL
// of Kubernetes Events, so failures stay countable for months.
package journal

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"
)

// Failure types.
const (
	TypeOOMKilled = "oom_killed"
	TypeErrorExit = "error_exit"
	TypeRestart   = "restart"
	TypeEvicted   = "evicted"
	TypeCrashLoop = "crash_loop_backoff"
	TypePVCFull   = "pvc_full"
	// TypeCardPrefix starts the type of a detected card, followed by its mode.
	TypeCardPrefix = "card:"
	// TypeFullPrefix starts the type of a predicted card whose usage reached
	// its capacity, followed by its mode: the outcome its forecast is judged on.
	TypeFullPrefix = "full:"
)

// staleAfter is how long a target may go unseen before its state is dropped.
const staleAfter = 15 * time.Minute

// Entry is one failure: a restart, or an episode of a condition from its start
// to its end.
type Entry struct {
	ID     string `json:"id"`
	Type   string `json:"type"`
	Level  string `json:"level"`
	Target string `json:"target"`
	// Workload owns the target, such as shop/Deployment/api for a pod, when
	// known; alerts name workloads, so outcomes are matched on it.
	Workload string     `json:"workload,omitempty"`
	Cause    string     `json:"cause,omitempty"`
	Source   string     `json:"source"`
	Start    time.Time  `json:"start"`
	End      *time.Time `json:"end,omitempty"`
}

// Store persists entries; writing an entry with the same id replaces it.
type Store interface {
	PutJournal(Entry) error
}

type counter struct {
	value float64
	seen  time.Time
}

type episode struct {
	entry Entry
	open  bool // false for a condition already active at first sight
	seen  time.Time
}

// Journal turns readings into entries. It is safe for concurrent use.
type Journal struct {
	mu       sync.Mutex
	store    Store
	counters map[string]*counter
	episodes map[string]*episode            // type and target -> active episode
	known    map[string]map[string]struct{} // types synced at least once
	errs     int
	owner    func(level, target string) string
	onNew    func(Entry)
}

// New returns a journal writing to store.
func New(store Store) *Journal {
	return &Journal{store: store, counters: map[string]*counter{}, episodes: map[string]*episode{}, known: map[string]map[string]struct{}{}}
}

// SetOwner sets how an entry's workload is found from its level and target.
func (j *Journal) SetOwner(owner func(level, target string) string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.owner = owner
}

// SetOnNew sets a callback for each new failure, not for an episode's end.
func (j *Journal) SetOnNew(fn func(Entry)) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.onNew = fn
}

// restartType names a restart by the container's last termination reason.
func restartType(reason string) string {
	switch reason {
	case "OOMKilled":
		return TypeOOMKilled
	case "Error", "ContainerCannotRun", "DeadlineExceeded", "StartError":
		return TypeErrorExit
	}
	return TypeRestart
}

// ObserveCounter reads a restart counter of target with the reason of its
// last termination. Each increase is one entry per restart. The first reading
// of a target is a baseline, and a counter that goes down (a new pod) resets
// it, so restarts before the engine saw the target are not counted.
func (j *Journal) ObserveCounter(source, level, target string, value float64, reason string, at time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	key := source + "\x00" + target
	c, ok := j.counters[key]
	if !ok || value < c.value {
		j.counters[key] = &counter{value: value, seen: at}
		return
	}
	for n := int(value - c.value); n > 0; n-- {
		j.write(Entry{Type: restartType(reason), Level: level, Target: target, Cause: reason, Source: source, Start: at}, fmt.Sprint(int(value)-n+1), true)
	}
	c.value, c.seen = value, at
}

// Sync reads the full set of targets where a condition of failure type holds
// now, with a cause each. A target that appears opens an episode, one that
// disappears closes it. Targets active at the first sync of a type are not
// new failures and are never written.
func (j *Journal) Sync(failureType, level string, active map[string]string, at time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	_, synced := j.known[failureType]
	if !synced {
		j.known[failureType] = map[string]struct{}{}
	}
	for target, cause := range active {
		key := failureType + "\x00" + target
		if ep, ok := j.episodes[key]; ok {
			ep.seen = at
			continue
		}
		ep := &episode{entry: Entry{Type: failureType, Level: level, Target: target, Cause: cause, Source: "condition", Start: at}, open: synced, seen: at}
		j.episodes[key] = ep
		if ep.open {
			j.write(ep.entry, "", true)
		}
	}
	prefix := failureType + "\x00"
	for key, ep := range j.episodes {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, still := active[strings.TrimPrefix(key, prefix)]; still {
			continue
		}
		if ep.open {
			end := at
			ep.entry.End = &end
			j.write(ep.entry, "", false)
		}
		delete(j.episodes, key)
	}
}

// write stores e under an id that is the same when the same failure is written
// again, so an episode's end replaces its start record.
func (j *Journal) write(e Entry, salt string, isNew bool) {
	if j.owner != nil && e.Workload == "" {
		e.Workload = j.owner(e.Level, e.Target)
	}
	sum := sha1.Sum([]byte(e.Type + "\x00" + e.Target + "\x00" + e.Start.UTC().Format(time.RFC3339Nano) + "\x00" + salt))
	e.ID = hex.EncodeToString(sum[:8])
	if err := j.store.PutJournal(e); err != nil {
		j.errs++
		return
	}
	if isNew && j.onNew != nil {
		j.onNew(e)
	}
}

// Errors returns how many entries could not be stored.
func (j *Journal) Errors() int {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.errs
}

// Prune forgets counters not read for staleAfter, such as deleted pods.
func (j *Journal) Prune(now time.Time) {
	j.mu.Lock()
	defer j.mu.Unlock()
	for key, c := range j.counters {
		if now.Sub(c.seen) > staleAfter {
			delete(j.counters, key)
		}
	}
}
