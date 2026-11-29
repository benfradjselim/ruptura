package main

import (
	"time"

	"github.com/benfradjselim/ruptura/internal/api"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

// outcomeLookback is how far back the journal is read to resolve open
// forecasts: longer than the longest card horizon plus its grace.
const outcomeLookback = 48 * time.Hour

// newOutcomes returns the alert recorder, with the predicted card modes of the
// catalog and the alerts left open before a restart.
func newOutcomes(store *storage.Store) *outcomes.Recorder {
	rec := outcomes.New(store)
	if catalog, err := sources.LoadCatalog(); err == nil {
		var modes []string
		for _, card := range catalog.Cards {
			if card.Kind == sources.CardPredicted || card.Kind == sources.CardDeadline {
				modes = append(modes, card.FailureMode)
			}
		}
		rec.SetCardModes(modes)
	}
	if open, err := store.ListAlerts(time.Now().Add(-outcomeLookback)); err == nil {
		rec.Restore(open)
	} else {
		logger.Default.Warn("outcomes: open alerts not restored", "err", err)
	}
	return rec
}

// recordOutcomes notes the failures shown now, asks a snapshot of each new
// alert, and resolves open forecasts against the journal.
func recordOutcomes(rec *outcomes.Recorder, store *storage.Store, failures []*api.FailureResult, now time.Time, snaps *snapshotter) {
	views := make([]outcomes.View, 0, len(failures))
	for _, f := range failures {
		views = append(views, outcomes.View{Level: f.Level, Target: f.Target, Workload: f.Workload,
			Mode: f.FailureMode, Kind: f.Kind, ETASeconds: f.ETASeconds})
	}
	for _, a := range rec.Observe(views, now) {
		snaps.Enqueue(snapshot.Request{Trigger: "alert", TriggerID: a.ID, Mode: a.Mode, Category: alertCategory(a), Level: a.Level, Target: a.Target, Workload: a.Workload, At: a.FirstSeen})
	}
	entries, err := store.ListJournal(now.Add(-outcomeLookback))
	if err != nil {
		logger.Default.Warn("outcomes: journal not read", "err", err)
		return
	}
	rec.Resolve(entries, now)
}

// alertCategory sets how long an alert's snapshot is kept: a forecast that
// will be scored, a detection, or an alert no failure type can score.
func alertCategory(a outcomes.Alert) string {
	switch a.Outcome {
	case outcomes.OutcomeDetected:
		return snapshot.CategoryDetectOnly
	case outcomes.OutcomeUnscorable:
		return snapshot.CategoryUnscorable
	}
	return snapshot.CategoryScored
}
