package main

import (
	"context"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/families"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

// familiesInterval is how often the metric names are read again.
const familiesInterval = time.Hour

// engineFamilies is the inventory of this engine, shared by the card poll and
// the API.
var engineFamilies = &familyState{}

// familyState keeps the latest inventory of signal families. It is safe for
// concurrent use.
type familyState struct {
	mu      sync.RWMutex
	inv     families.Inventory
	skipped []string
}

func (s *familyState) set(inv families.Inventory) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.inv = inv
}

func (s *familyState) get() families.Inventory {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inv
}

// Snapshot returns the families and the cards skipped at the last poll, for the API.
func (s *familyState) Snapshot() (families.Inventory, []string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.inv, append([]string(nil), s.skipped...)
}

// metricNamer is the part of *sources.Thanos that lists metric names.
type metricNamer interface {
	MetricNames(ctx context.Context) ([]string, error)
}

// discoverFamilies reads the metric names now and every familiesInterval. A
// failed read keeps the previous inventory.
func discoverFamilies(ctx context.Context, source metricNamer, registry []sources.Family, state *familyState) {
	read := func() {
		names, err := source.MetricNames(ctx)
		if err != nil {
			logger.Default.Warn("signal families: metric names not read", "err", err)
			return
		}
		state.set(families.Discover(registry, names))
	}
	read()
	go func() {
		ticker := time.NewTicker(familiesInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				read()
			}
		}
	}()
}

// activeCards leaves out the cards that need a metric of a family the cluster
// lacks, and records which were left out.
func activeCards(cards []sources.Card, state *familyState) []sources.Card {
	inv := state.get()
	out := make([]sources.Card, 0, len(cards))
	var skipped []string
	for _, c := range cards {
		if missingFor(inv, c) {
			skipped = append(skipped, c.ID)
			continue
		}
		out = append(out, c)
	}
	state.mu.Lock()
	state.skipped = skipped
	state.mu.Unlock()
	return out
}

func missingFor(inv families.Inventory, c sources.Card) bool {
	for _, q := range []string{c.Usage, c.Capacity, c.Value, c.Sampled} {
		if q != "" && len(inv.Missing(q)) > 0 {
			return true
		}
	}
	return false
}
