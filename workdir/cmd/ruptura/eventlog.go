package main

import (
	"context"
	"time"

	"github.com/benfradjselim/ruptura/internal/api"
	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/eventlog"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

const (
	// eventFlushInterval is how often recorded Event groups are written.
	eventFlushInterval = 30 * time.Second
	// eventCapPerNamespaceMinute caps the new Event groups of one namespace in
	// one minute; repeats of a known group are only counted. A proposal, to
	// confirm against the lab measurement.
	eventCapPerNamespaceMinute = 60
)

// startEventLog records every cluster Event into the store until ctx ends, and
// returns the recorder, or nil without workload discovery.
func startEventLog(ctx context.Context, inf *discovery.Informer, store *storage.Store) *eventlog.Recorder {
	if inf == nil || store == nil {
		return nil
	}
	rec := eventlog.New(store, eventlog.Limits{NewGroupsPerNamespaceMinute: eventCapPerNamespaceMinute}, time.Now())
	go inf.RunEventWatch(ctx, rec.Observe)
	go func() {
		ticker := time.NewTicker(eventFlushInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				rec.Flush(time.Now())
				return
			case now := <-ticker.C:
				rec.Flush(now)
			}
		}
	}()
	logger.Default.Info("event log active", "capPerNamespaceMinute", eventCapPerNamespaceMinute)
	return rec
}

// eventLogReader gives snapshots the recorded Events of a period.
func eventLogReader(rec *eventlog.Recorder, store *storage.Store) func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error) {
	return func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error) {
		groups, err := store.ListEventGroups(from, to)
		if err != nil {
			return nil, nil, time.Time{}, err
		}
		losses, err := store.ListEventLosses(from)
		if err != nil {
			return nil, nil, time.Time{}, err
		}
		return groups, losses, rec.Stats().Since, nil
	}
}

// eventLogStats reports the recorder's counts and the stored volume, for the API.
type eventLogStats struct {
	rec   *eventlog.Recorder
	store *storage.Store
}

func (s eventLogStats) EventLogStats() (api.EventLogStats, error) {
	groups, groupBytes, err := s.store.PrefixSize("ev:")
	if err != nil {
		return api.EventLogStats{}, err
	}
	losses, lossBytes, err := s.store.PrefixSize("evl:")
	if err != nil {
		return api.EventLogStats{}, err
	}
	return api.EventLogStats{Recorder: s.rec.Stats(), StoredGroups: groups, StoredGroupBytes: groupBytes,
		StoredLosses: losses, StoredLossBytes: lossBytes, CapPerNamespaceMinute: eventCapPerNamespaceMinute,
		RetentionDays: int(storage.EventLogTTL.Hours() / 24)}, nil
}
