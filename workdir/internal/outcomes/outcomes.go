// Package outcomes records every alert the engine shows and resolves it
// against the failure journal: a forecast followed by its failure in time is a
// true positive, a forecast whose horizon passes without one is a false
// positive, and a failure no forecast announced is missed. These outcomes are
// what the track record, calibration and any learned layer are measured on.
package outcomes

import (
	"crypto/sha1"
	"encoding/hex"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/journal"
)

// Alert kinds, as the API names them.
const (
	KindPredicted = "predicted"
	KindDetected  = "detected"
)

// Outcomes.
const (
	OutcomeOpen          = "open"
	OutcomeTruePositive  = "true_positive"
	OutcomeLate          = "late"
	OutcomeFalsePositive = "false_positive"
	OutcomeDetected      = "detected"
	OutcomeUnscorable    = "unscorable"
)

const (
	// minLead is the shortest warning that counts: a forecast closer to the
	// failure than this left no time to act.
	minLead = 5 * time.Minute
	// minGrace is the least time after a forecast's horizon that its failure
	// may still come and count; the grace is half the horizon when larger.
	minGrace = 15 * time.Minute
)

// failureTypes are the journal types each engine mode announces. A predicted
// card mode m also matches full:m, the journal entry of its capacity reached.
var failureTypes = map[string][]string{
	"saturation":         {journal.TypeOOMKilled},
	"oom_killed":         {journal.TypeOOMKilled},
	"replica_divergence": {journal.TypeOOMKilled},
	"release_regression": {journal.TypeOOMKilled},
	"recurrent_failure":  {journal.TypeOOMKilled, journal.TypeErrorExit, journal.TypeRestart},
}

// Predictable reports the journal types a forecast can announce, the ones a
// failure counts as missed for: an OOM kill and a capacity reached. Every other
// failure is detect-only. The rule is fixed before any scoring (learning
// engine design, Phase 0.6) and not tuned on results.
func Predictable(failureType string) bool {
	return failureType == journal.TypeOOMKilled || strings.HasPrefix(failureType, journal.TypeFullPrefix)
}

// View is one failure as the API shows it now.
type View struct {
	Level, Target, Workload, Mode, Kind string
	ETASeconds                          int
}

// Alert is one shown failure, from its first sight, and its outcome.
type Alert struct {
	ID          string     `json:"id"`
	Level       string     `json:"level"`
	Target      string     `json:"target"`
	Workload    string     `json:"workload,omitempty"`
	Mode        string     `json:"mode"`
	Kind        string     `json:"kind"`
	FirstSeen   time.Time  `json:"firstSeen"`
	LastSeen    time.Time  `json:"lastSeen"`
	ETASeconds  int        `json:"etaSeconds,omitempty"`
	Horizon     time.Time  `json:"horizon,omitempty"`
	Outcome     string     `json:"outcome"`
	Failure     string     `json:"failure,omitempty"`
	LeadSeconds int        `json:"leadSeconds,omitempty"`
	ResolvedAt  *time.Time `json:"resolvedAt,omitempty"`
}

// Store persists alerts; writing an alert with the same id replaces it.
type Store interface {
	PutAlert(Alert) error
}

// Recorder follows the alerts shown and resolves them. It is safe for
// concurrent use.
type Recorder struct {
	mu    sync.Mutex
	store Store
	open  map[string]*Alert // shown or unresolved alerts, by key
	errs  int
	// cards are the modes of predicted and deadline catalog cards, whose
	// failure is journaled as full:<mode>.
	cards map[string]bool
}

// New returns a recorder writing to store.
func New(store Store) *Recorder {
	return &Recorder{store: store, open: map[string]*Alert{}, cards: map[string]bool{}}
}

// SetCardModes names the modes of predicted and deadline catalog cards.
func (r *Recorder) SetCardModes(modes []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, m := range modes {
		r.cards[m] = true
	}
}

// Restore reloads unresolved alerts after an engine restart.
func (r *Recorder) Restore(alerts []Alert) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := range alerts {
		if alerts[i].Outcome == OutcomeOpen {
			a := alerts[i]
			r.open[key(a.Kind, a.Mode, a.Target)] = &a
		}
	}
}

func key(kind, mode, target string) string { return kind + "\x00" + mode + "\x00" + target }

// Observe records the failures shown at now and returns the new alerts. A
// failure not open yet is a new alert, stamped with its first horizon; a
// detected failure is a detection and needs no resolution; a forecast of a
// mode no failure type is known for is kept as unscorable.
func (r *Recorder) Observe(views []View, now time.Time) []Alert {
	r.mu.Lock()
	defer r.mu.Unlock()
	var fresh []Alert
	for _, v := range views {
		k := key(v.Kind, v.Mode, v.Target)
		if a, ok := r.open[k]; ok {
			a.LastSeen = now
			continue
		}
		a := &Alert{Level: v.Level, Target: v.Target, Workload: v.Workload, Mode: v.Mode, Kind: v.Kind,
			FirstSeen: now, LastSeen: now, ETASeconds: v.ETASeconds, Outcome: OutcomeOpen}
		sum := sha1.Sum([]byte(k + "\x00" + now.UTC().Format(time.RFC3339Nano)))
		a.ID = hex.EncodeToString(sum[:8])
		switch {
		case v.Kind != KindPredicted:
			a.Outcome = OutcomeDetected
		case !r.scorable(v.Mode):
			a.Outcome = OutcomeUnscorable
		default:
			a.Horizon = now.Add(time.Duration(v.ETASeconds) * time.Second)
		}
		r.open[k] = a
		r.write(*a)
		fresh = append(fresh, *a)
	}
	// A detection or unscorable alert no longer shown is done; a new sight of
	// the same failure later is a new alert.
	shown := make(map[string]bool, len(views))
	for _, v := range views {
		shown[key(v.Kind, v.Mode, v.Target)] = true
	}
	for k, a := range r.open {
		if !shown[k] && a.Outcome != OutcomeOpen {
			r.write(*a)
			delete(r.open, k)
		}
	}
	return fresh
}

// scorable reports whether a forecast's failure can be found in the journal.
func (r *Recorder) scorable(mode string) bool {
	_, ok := failureTypes[mode]
	return ok || r.cards[mode]
}

func grace(eta time.Duration) time.Duration {
	if g := eta / 2; g > minGrace {
		return g
	}
	return minGrace
}

// Resolve settles open forecasts against the journal at now: the first
// matching failure that starts after the alert and within its horizon plus the
// grace makes it a true positive, or late when the lead is under minLead; a
// passed horizon with no such failure makes it a false positive.
func (r *Recorder) Resolve(failures []journal.Entry, now time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sort.Slice(failures, func(i, j int) bool { return failures[i].Start.Before(failures[j].Start) })
	for k, a := range r.open {
		if a.Outcome != OutcomeOpen {
			continue
		}
		deadline := a.Horizon.Add(grace(a.Horizon.Sub(a.FirstSeen)))
		for _, f := range failures {
			if f.Start.Before(a.FirstSeen) || f.Start.After(deadline) || !r.matches(*a, f) {
				continue
			}
			lead := f.Start.Sub(a.FirstSeen)
			a.Outcome, a.Failure, a.LeadSeconds = OutcomeTruePositive, f.ID, int(lead.Seconds())
			if lead < minLead {
				a.Outcome = OutcomeLate
			}
			break
		}
		if a.Outcome == OutcomeOpen && now.After(deadline) {
			a.Outcome = OutcomeFalsePositive
		}
		if a.Outcome != OutcomeOpen {
			at := now
			a.ResolvedAt = &at
			r.write(*a)
			delete(r.open, k)
		}
	}
}

// matches reports whether failure f is of a type the alert's mode announces,
// on the alert's object or workload.
func (r *Recorder) matches(a Alert, f journal.Entry) bool {
	sameObject := f.Target == a.Target || (f.Workload != "" && (f.Workload == a.Target || f.Workload == a.Workload))
	if !sameObject {
		return false
	}
	if r.cards[a.Mode] && f.Type == journal.TypeFullPrefix+a.Mode {
		return true
	}
	for _, t := range failureTypes[a.Mode] {
		if f.Type == t {
			return true
		}
	}
	return false
}

func (r *Recorder) write(a Alert) {
	if err := r.store.PutAlert(a); err != nil {
		r.errs++
	}
}

// Errors returns how many alerts could not be stored.
func (r *Recorder) Errors() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.errs
}

// Summary counts outcomes of alerts first seen, and failures started, in a period.
type Summary struct {
	Alerts            int `json:"alerts"`
	Open              int `json:"open"`
	TruePositives     int `json:"truePositives"`
	Late              int `json:"late"`
	FalsePositives    int `json:"falsePositives"`
	Detected          int `json:"detected"`
	Unscorable        int `json:"unscorable"`
	PredictableFails  int `json:"predictableFailures"`
	Missed            int `json:"missed"`
	MedianLeadSeconds int `json:"medianLeadSeconds"`
	// DetectOnly counts the failures not predictable by the current engine,
	// such as a crash at start or an error exit: they are detected, not scored.
	DetectOnly int `json:"detectOnly"`
	// Confirmed and Rejected count the verdicts people gave on these alerts.
	Confirmed int `json:"confirmed"`
	Rejected  int `json:"rejected"`
}

// Summarize counts the outcomes of alerts first seen in [from, to] and the
// predictable failures started in it; a failure is missed when no alert
// announced it at least minLead ahead.
func Summarize(alerts []Alert, failures []journal.Entry, from, to time.Time) Summary {
	var s Summary
	credited := map[string]bool{}
	var leads []int
	for _, a := range alerts {
		if a.FirstSeen.Before(from) || a.FirstSeen.After(to) {
			continue
		}
		s.Alerts++
		switch a.Outcome {
		case OutcomeOpen:
			s.Open++
		case OutcomeTruePositive:
			s.TruePositives++
			credited[a.Failure] = true
			leads = append(leads, a.LeadSeconds)
		case OutcomeLate:
			s.Late++
		case OutcomeFalsePositive:
			s.FalsePositives++
		case OutcomeDetected:
			s.Detected++
		case OutcomeUnscorable:
			s.Unscorable++
		}
	}
	for _, f := range failures {
		if f.Start.Before(from) || f.Start.After(to) {
			continue
		}
		if !Predictable(f.Type) {
			s.DetectOnly++
			continue
		}
		s.PredictableFails++
		if !credited[f.ID] {
			s.Missed++
		}
	}
	if len(leads) > 0 {
		sort.Ints(leads)
		s.MedianLeadSeconds = leads[len(leads)/2]
	}
	return s
}
