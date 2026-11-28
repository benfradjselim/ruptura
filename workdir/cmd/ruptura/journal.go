package main

import (
	"context"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/pkg/outage"
)

// journalOutage reports Prometheus outages seen by the journal poll once each.
var journalOutage = outage.New("failure journal: Prometheus", warnf)

// pollJournal reads every journal source once. A source whose query fails is
// skipped for this poll: its counters and episodes keep their last state.
func pollJournal(ctx context.Context, source vectorSource, entries []sources.JournalSource, j *journal.Journal, now time.Time) {
	failed := false
	for _, js := range entries {
		var err error
		switch js.Kind {
		case sources.JournalCounter:
			err = pollJournalCounter(ctx, source, js, j, now)
		case sources.JournalCondition:
			err = pollJournalCondition(ctx, source, js, j, now)
		}
		if err != nil {
			journalOutage.Failed("journal "+js.Type, err)
			failed = true
		}
	}
	if !failed {
		journalOutage.Succeeded()
	}
	j.Prune(now)
}

func pollJournalCounter(ctx context.Context, source vectorSource, js sources.JournalSource, j *journal.Journal, now time.Time) error {
	values, err := source.QueryVector(ctx, js.Query)
	if err != nil {
		return err
	}
	reasons := map[string]string{}
	if js.Reason != "" {
		series, err := source.QueryVector(ctx, js.Reason)
		if err != nil {
			return err
		}
		for _, s := range series {
			if target, ok := labelTarget(js.Target, s.Labels); ok {
				reasons[target] = s.Labels[js.ReasonLabel]
			}
		}
	}
	for _, s := range values {
		if target, ok := labelTarget(js.Target, s.Labels); ok {
			j.ObserveCounter(js.Type, js.Level, target, s.Value, reasons[target], now)
		}
	}
	return nil
}

func pollJournalCondition(ctx context.Context, source vectorSource, js sources.JournalSource, j *journal.Journal, now time.Time) error {
	values, err := source.QueryVector(ctx, js.Query)
	if err != nil {
		return err
	}
	active := map[string]string{}
	for _, s := range values {
		if target, ok := labelTarget(js.Target, s.Labels); ok {
			active[target] = js.Cause
		}
	}
	j.Sync(js.Type, js.Level, active, now)
	return nil
}

// journalCards records every detected card finding as a failure episode of
// type card:<mode>, and every predicted card whose usage reached its capacity
// as full:<mode>, from the state at now. Forecasts themselves are not failures,
// and a detected finding already true at the engine's first reading began at
// an unknown time, so both are left out.
func journalCards(objects *failuremodes.Objects, cards []sources.Card, j *journal.Journal, now time.Time) {
	levels := map[string]string{}
	for _, card := range cards {
		levels[card.ID] = card.Level
	}
	active := map[string]map[string]string{}
	for _, f := range objects.Findings(now) {
		if f.Predicted || f.PreExisting {
			continue
		}
		failureType := journal.TypeCardPrefix + string(f.Estimate.Mode)
		if active[failureType] == nil {
			active[failureType] = map[string]string{}
		}
		active[failureType][f.Target] = f.Card
	}
	for _, f := range objects.Reached(now) {
		failureType := journal.TypeFullPrefix + string(f.Estimate.Mode)
		if active[failureType] == nil {
			active[failureType] = map[string]string{}
		}
		active[failureType][f.Target] = f.Card
	}
	for _, card := range cards {
		prefix := journal.TypeCardPrefix
		switch card.Kind {
		case sources.CardPredicted, sources.CardDeadline:
			prefix = journal.TypeFullPrefix
		}
		for _, mode := range cardModes(card) {
			j.Sync(prefix+mode, levels[card.ID], active[prefix+mode], now)
		}
	}
}

// podOwner finds the workload of a pod-level journal target, namespace/pod or
// namespace/pod/container, from the discovered pods.
func podOwner(inf *discovery.Informer) func(level, target string) string {
	return func(level, target string) string {
		if inf == nil || level != "pod" {
			return ""
		}
		parts := strings.SplitN(target, "/", 3)
		if len(parts) < 2 {
			return ""
		}
		kind, name, ok := inf.ResolvePodOwner(parts[0], parts[1])
		if !ok {
			return ""
		}
		return parts[0] + "/" + kind + "/" + name
	}
}

// cardModes lists the failure modes a card can report.
func cardModes(card sources.Card) []string {
	if card.ModeLabel == "" {
		return []string{card.FailureMode}
	}
	out := make([]string, 0, len(card.Modes))
	for _, mode := range card.Modes {
		out = append(out, mode)
	}
	return out
}

// labelTarget joins the values of the named labels with "/".
func labelTarget(names []string, labels map[string]string) (string, bool) {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		if labels[name] == "" {
			return "", false
		}
		parts = append(parts, labels[name])
	}
	return strings.Join(parts, "/"), true
}
