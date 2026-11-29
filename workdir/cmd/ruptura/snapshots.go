package main

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/callgraph"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

const (
	// snapshotQueue bounds the snapshots waiting to be taken; a full queue
	// drops the new one and counts it.
	snapshotQueue = 64
	// snapshotEvery is the least time between two snapshots of the same object
	// and mode.
	snapshotEvery = 10 * time.Minute
	// snapshotTimeout bounds the queries of one snapshot.
	snapshotTimeout = 2 * time.Minute
)

// snapshotter takes snapshots one at a time in the background.
type snapshotter struct {
	store   *storage.Store
	src     snapshot.Sources
	queue   chan snapshot.Request
	mu      sync.Mutex
	last    map[string]time.Time
	dropped int
	taken   int
}

func newSnapshotter(store *storage.Store, src snapshot.Sources) *snapshotter {
	return &snapshotter{store: store, src: src, queue: make(chan snapshot.Request, snapshotQueue), last: map[string]time.Time{}}
}

// Enqueue asks for a snapshot; a repeat within snapshotEvery is ignored.
func (s *snapshotter) Enqueue(req snapshot.Request) {
	if s == nil {
		return
	}
	key := req.Target + "\x00" + req.Mode
	s.mu.Lock()
	if last, ok := s.last[key]; ok && req.At.Sub(last) < snapshotEvery {
		s.mu.Unlock()
		return
	}
	s.last[key] = req.At
	for k, t := range s.last {
		if req.At.Sub(t) > snapshotEvery {
			delete(s.last, k)
		}
	}
	s.mu.Unlock()
	select {
	case s.queue <- req:
	default:
		s.mu.Lock()
		s.dropped++
		s.mu.Unlock()
	}
}

// Run takes the queued snapshots until ctx ends.
func (s *snapshotter) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-s.queue:
			s.take(ctx, req)
		}
	}
}

func (s *snapshotter) take(ctx context.Context, req snapshot.Request) {
	ctx, cancel := context.WithTimeout(ctx, snapshotTimeout)
	defer cancel()
	sum := sha1.Sum([]byte(req.Trigger + "\x00" + req.TriggerID + "\x00" + req.Target + "\x00" + req.At.UTC().Format(time.RFC3339Nano)))
	snap := snapshot.Build(ctx, s.src, req, hex.EncodeToString(sum[:8]))
	raw, err := json.Marshal(snap)
	if err != nil {
		logger.Default.Warn("snapshot not encoded", "err", err)
		return
	}
	statuses := make(map[string]string, len(snap.Families))
	for name, f := range snap.Families {
		statuses[name] = f.Status
	}
	meta := storage.SnapshotMeta{ID: snap.ID, Trigger: req.Trigger, Mode: req.Mode, Level: req.Level, Target: req.Target, At: req.At, Families: statuses}
	if err := s.store.PutSnapshot(meta, raw); err != nil {
		logger.Default.Warn("snapshot not stored", "err", err)
		return
	}
	s.mu.Lock()
	s.taken++
	s.mu.Unlock()
}

// Counts returns the snapshots taken and dropped since start.
func (s *snapshotter) Counts() (taken, dropped int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.taken, s.dropped
}

// serviceNames finds the names a workload has in trace service graphs, by the
// call graph's rule: its own name in its namespace, plus the names of the
// Route or Ingress entries that reach it.
func serviceNames(graph func() callgraph.Graph) func(workload string) []string {
	return func(workload string) []string {
		parts := strings.Split(workload, "/")
		if len(parts) != 3 {
			return nil
		}
		out := []string{parts[2]}
		for _, e := range graph().Entries {
			if e.ID() == workload && e.Service != "" && e.Service != parts[2] {
				out = append(out, e.Service)
			}
		}
		return out
	}
}
