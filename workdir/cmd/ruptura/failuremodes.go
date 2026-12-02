package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
	"github.com/benfradjselim/ruptura/pkg/outage"
)

const (
	failureModePollInterval = 30 * time.Second
	// youngSignal is the catalog signal the young-pod OOM path reads: memory
	// against the container limit.
	youngSignal       = "memory_saturation"
	failureModePodTTL = 10 * time.Minute
	// failureModeSaveInterval is how often the tracker state is saved, so a
	// restart loses at most this much history.
	failureModeSaveInterval = time.Minute
)

// startFailureModes polls the configured Thanos endpoint and feeds the tracker.
// It returns nil when no endpoint is configured, and reports every failure.
func startFailureModes(ctx context.Context, url string, inf *discovery.Informer, store *storage.Store, limits *ceilings, objects *failuremodes.Objects, readers map[string]objectSource, snaps *snapshotter) *failuremodes.Tracker {
	if url == "" {
		return nil
	}
	if inf == nil {
		logger.Default.Warn("failure modes disabled: workload discovery is unavailable")
		return nil
	}
	catalog, err := sources.LoadCatalog()
	if err != nil {
		logger.Default.Warn("failure modes disabled: catalog", "err", err)
		return nil
	}
	source, err := sources.NewPrometheus(prometheusConfig(url))
	if err != nil {
		logger.Default.Warn("failure modes disabled: thanos client", "err", err)
		return nil
	}
	tracker := failuremodes.NewTracker()
	// The young-pod OOM path is experimental and off unless asked for.
	tracker.SetYoungPath(os.Getenv("RUPTURA_YOUNG_OOM") == "true")
	restoreFailureHistory(tracker, store)
	restoreTrackerState(tracker, store, time.Now())
	startCeilings(ctx, limits, source, inf, os.Getenv("RUPTURA_INFERRED_CEILINGS") == "false")
	cards := catalog.CardsFor(inputProfile())
	discoverFamilies(ctx, source, catalog.Families, engineFamilies)
	failureJournal := journal.New(store)
	failureJournal.SetOwner(podOwner(inf))
	failureJournal.SetOnNew(func(e journal.Entry) {
		category := snapshot.CategoryDetectOnly
		if outcomes.Predictable(e.Type) {
			category = snapshot.CategoryScored
		}
		snaps.Enqueue(snapshot.Request{Trigger: "failure", TriggerID: e.ID, Mode: e.Type, Category: category, Level: e.Level, Target: e.Target, Workload: e.Workload, At: e.Start})
	})
	go func() {
		ticker := time.NewTicker(failureModePollInterval)
		defer ticker.Stop()
		var saved time.Time
		for {
			pollFailureModes(ctx, source, catalog, inf, tracker, limits)
			pollCards(ctx, source, activeCards(cards, engineFamilies), objects, time.Now())
			pollSourceCards(cards, readers, objects, time.Now())
			pollJournal(ctx, source, catalog.Journal, failureJournal, time.Now())
			journalCards(objects, cards, failureJournal, time.Now())
			if now := time.Now(); now.Sub(saved) >= failureModeSaveInterval {
				saveTrackerState(tracker, store, now)
				saved = now
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	logger.Default.Info("failure modes active", "signals", len(catalog.Signals), "cards", len(cards))
	return tracker
}

// newCeilings returns the ceilings with the namespace defaults in raw. An
// unreadable value is reported and ignored, so inference still applies.
func newCeilings(raw string) *ceilings {
	defaults, err := parseDefaultLimits(raw)
	if err != nil {
		logger.Default.Warn("failure modes: default memory limits ignored", "err", err)
		defaults = nil
	}
	return &ceilings{defaults: defaults}
}

// failureModesOutage reports Prometheus outages seen by the failure mode poll
// once each.
var failureModesOutage = outage.New("failure modes: Prometheus", warnf)

// shadowForecasts turns on one log line per cycle and workload listing every
// forecast the tracker holds, the reference of pre-registered API tests. Off
// unless RUPTURA_SHADOW_FORECASTS=true.
var shadowForecasts = os.Getenv("RUPTURA_SHADOW_FORECASTS") == "true"

// logShadowForecasts writes the shadow line of each workload holding a forecast.
func logShadowForecasts(tracker *failuremodes.Tracker, now time.Time) {
	for _, workload := range tracker.Workloads(now) {
		forecasts := tracker.Forecasts(workload, now)
		if len(forecasts) == 0 {
			continue
		}
		modes := make([]string, len(forecasts))
		etas := make([]string, len(forecasts))
		for i, f := range forecasts {
			modes[i], etas[i] = string(f.Mode), strconv.Itoa(int(f.ETF.Seconds()))
		}
		logger.Default.Info("shadow forecasts", "workload", workload, "modes", strings.Join(modes, ","), "etas", strings.Join(etas, ","))
	}
}

// youngLogSamples is the sample count at which an incarnation's young-pod
// inputs are logged once, so they can be checked before a kill (W4).
const youngLogSamples = 3

// logYoungInputs logs the inputs of the young-pod path once per incarnation.
func logYoungInputs(tracker *failuremodes.Tracker, workload, pod string) {
	cur, prev, ok := tracker.YoungInputs(workload, pod)
	if !ok || len(cur.Points) != youngLogSamples {
		return
	}
	last := cur.Points[len(cur.Points)-1]
	logger.Default.Info("young pod inputs", "workload", workload, "pod", pod, "started", cur.Start.UTC().Format(time.RFC3339),
		"age", last.Age.String(), "samples", len(cur.Points), "previous_incarnations", len(prev))
}

// warnf writes a formatted warning.
func warnf(format string, args ...interface{}) {
	logger.Default.Warn(fmt.Sprintf(format, args...))
}

func pollFailureModes(ctx context.Context, source *sources.Thanos, catalog sources.Catalog, inf *discovery.Informer, tracker *failuremodes.Tracker, limits *ceilings) {
	now := time.Now()
	failed := false
	for _, signal := range catalog.Signals {
		readings, err := source.Collect(ctx, signal)
		if err != nil {
			failureModesOutage.Failed("signal "+signal.Name, err)
			failed = true
			continue
		}
		for _, reading := range readings {
			kind, name, ok := inf.ResolvePodOwner(reading.Namespace, reading.Pod)
			if !ok {
				continue
			}
			workload := reading.Namespace + "/" + kind + "/" + name
			pod := reading.Namespace + "/" + reading.Pod
			tracker.ObserveRetiring(workload, pod, inf.PodRetiring(reading.Namespace, reading.Pod))
			if signal.Mode == "condition" {
				tracker.ObserveCondition(workload, pod, now, reading.Usage)
				continue
			}
			if version, ok := inf.PodReplicaSet(reading.Namespace, reading.Pod); ok {
				tracker.ObserveVersion(pod, version)
			}
			if reading.RestartsOnly {
				tracker.ObserveRestarts(workload, pod, now, reading.Restarts)
				continue
			}
			if reading.Capacity <= 0 && signal.Mode == "saturation" {
				if ceiling, from, ok := limits.lookup(reading.Namespace, workload); ok {
					tracker.ObserveUnlimited(workload, pod, now, reading.Usage, ceiling, from, reading.Restarts)
					continue
				}
			}
			tracker.Observe(workload, pod, now, reading.Usage, reading.Capacity, reading.Restarts)
			if signal.Name == youngSignal && reading.Capacity > 0 {
				if started, ok := inf.PodStarted(reading.Namespace, reading.Pod); ok {
					tracker.ObserveYoung(workload, pod, reading.At, started, reading.Usage, reading.Capacity)
					logYoungInputs(tracker, workload, pod)
				}
			}
		}
	}
	if !failed {
		failureModesOutage.Succeeded()
	}
	observeWarningEvents(ctx, inf, tracker)
	tracker.Prune(now.Add(-failureModePodTTL))
	if shadowForecasts {
		logShadowForecasts(tracker, now)
	}
}

func observeWarningEvents(ctx context.Context, inf *discovery.Informer, tracker *failuremodes.Tracker) {
	events, err := inf.ListWarningEvents(ctx)
	if err != nil {
		logger.Default.Warn("failure modes: list events failed", "err", err)
		return
	}
	for _, event := range events {
		kind, name, ok := inf.ResolvePodOwner(event.Namespace, event.Pod)
		if !ok {
			continue
		}
		workload := event.Namespace + "/" + kind + "/" + name
		tracker.ObserveEvent(workload, event.Namespace+"/"+event.Pod, event.Reason, event.Message, event.At)
	}
}

// saveTrackerState writes the tracker's recent readings to storage. A nil
// tracker, as when failure modes are disabled, saves nothing.
func saveTrackerState(tracker *failuremodes.Tracker, store *storage.Store, now time.Time) {
	if tracker == nil {
		return
	}
	data, err := failuremodes.EncodeState(tracker.Snapshot(now))
	if err == nil {
		err = store.PutTrackerState(data)
	}
	if err != nil {
		logger.Default.Warn("failure modes: state not saved", "err", err)
	}
}

// restoreTrackerState reloads the readings saved before a restart, so forecasts
// resume without a new warm-up. A missing or unreadable state starts cold.
func restoreTrackerState(tracker *failuremodes.Tracker, store *storage.Store, now time.Time) {
	data, err := store.GetTrackerState()
	if err != nil {
		logger.Default.Warn("failure modes: state not restored", "err", err)
		return
	}
	if len(data) == 0 {
		return
	}
	state, err := failuremodes.DecodeState(data)
	if err != nil {
		logger.Default.Warn("failure modes: state not restored", "err", err)
		return
	}
	tracker.Restore(state, now)
	logger.Default.Info("failure modes: state restored", "pods", len(state.Pods), "saved_at", time.Unix(state.At, 0).UTC())
}

// restoreFailureHistory reloads saved failures and saves each new one, so a restart
// keeps the rhythm of a workload.
func restoreFailureHistory(tracker *failuremodes.Tracker, store *storage.Store) {
	saved, err := store.ListFailures()
	if err != nil {
		logger.Default.Warn("failure modes: history not restored", "err", err)
	}
	for workload, times := range saved {
		tracker.RestoreFailures(workload, times)
	}
	outcomes, err := store.ListOutcomes()
	if err != nil {
		logger.Default.Warn("failure modes: track record not restored", "err", err)
	}
	for _, outcome := range outcomes {
		tracker.RestoreOutcome(outcome.At, outcome.Lead)
	}
	tracker.SetOutcomeRecorder(func(at time.Time, lead time.Duration) {
		if err := store.PutOutcome(at, lead); err != nil {
			logger.Default.Warn("failure modes: track record not saved", "err", err)
		}
	})
	tracker.SetFailureRecorder(func(workload string, at time.Time) {
		if err := store.PutFailure(workload, at); err != nil {
			logger.Default.Warn("failure modes: history not saved", "err", err)
		}
	})
}
