package failuremodes

import (
	"math/rand"
	"testing"
	"time"
)

func failuresEvery(start time.Time, gaps ...time.Duration) []time.Time {
	times := []time.Time{start}
	for _, gap := range gaps {
		start = start.Add(gap)
		times = append(times, start)
	}
	return times
}

func TestNextFailure(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	m := time.Minute
	regular := failuresEvery(start, 30*m, 31*m, 30*m, 29*m, 30*m, 31*m)
	last := regular[len(regular)-1]
	cases := []struct {
		name    string
		times   []time.Time
		now     time.Time
		want    bool
		wantETA time.Duration
	}{
		{"too few failures", regular[:5], last, false, 0},
		{"regular failures", regular, last.Add(5 * m), true, 25 * m},
		{"overdue within tolerance", regular, last.Add(33 * m), true, 0},
		{"long overdue stops", regular, last.Add(50 * m), false, 0},
		{"bursts of failures are not a rhythm", failuresEvery(start, 2*m, 2*m, 88*m, 2*m, 2*m, 60*m, 2*m, 2*m, 120*m, 2*m), start.Add(282 * m).Add(10 * time.Second), false, 0},
		{"one long pause keeps the rhythm", failuresEvery(start, 30*m, 30*m, 300*m, 30*m, 30*m, 30*m), start.Add(470 * m), true, 10 * m},
		{"irregular failures", failuresEvery(start, 5*m, 40*m, 12*m, 70*m, 3*m, 25*m), start.Add(160 * m), false, 0},
	}
	for _, c := range cases {
		eta, _, confidence, ok := nextFailure(c.times, c.now)
		if ok != c.want {
			t.Errorf("%s: ok = %v, want %v", c.name, ok, c.want)
			continue
		}
		if ok && (eta != c.wantETA || confidence <= 0 || confidence > 1) {
			t.Errorf("%s: eta = %v, confidence = %v, want %v", c.name, eta, confidence, c.wantETA)
		}
	}
}

func TestNextFailure_RandomGapsStaySilent(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	warned, total := 0, 0
	for round := 0; round < 200; round++ {
		times := []time.Time{start}
		for i := 0; i < 12; i++ {
			gap := time.Duration(rng.ExpFloat64()*30*60) * time.Second
			times = append(times, times[len(times)-1].Add(gap))
			if len(times) >= recurrenceMinFailures {
				total++
				if _, _, _, ok := nextFailure(times, times[len(times)-1].Add(time.Minute)); ok {
					warned++
				}
			}
		}
	}
	if warned*20 > total {
		t.Errorf("warned %d of %d on random failures, want at most 5 percent", warned, total)
	}
}

func TestTracker_RecurrentFailure(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	for i := 0; i <= 7; i++ {
		tr.ObserveRestarts("w", "n/p", start.Add(time.Duration(i)*30*time.Minute), i)
	}
	est, ok := tr.Worst("w", start.Add(225*time.Minute))
	if !ok || est.Mode != ModeRecurrentFailure || est.ETF != 15*time.Minute {
		t.Errorf("estimate = %+v, %v", est, ok)
	}
}

func TestTracker_RecurrenceSpansReplacedPods(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	for i := 0; i <= 4; i++ {
		tr.ObserveRestarts("w", "n/old", start.Add(time.Duration(i)*30*time.Minute), i)
	}
	for i := 0; i <= 4; i++ {
		tr.ObserveRestarts("w", "n/new", start.Add(time.Duration(i+4)*30*time.Minute), i)
	}
	if est, ok := tr.Worst("w", start.Add(255*time.Minute)); !ok || est.Mode != ModeRecurrentFailure {
		t.Errorf("estimate = %+v, %v", est, ok)
	}
}

func TestTracker_HistorySurvivesPrunedPods(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	for i := 0; i <= 3; i++ {
		tr.ObserveRestarts("w", "n/old", start.Add(time.Duration(i)*30*time.Minute), i)
	}
	tr.Prune(start.Add(2 * time.Hour))
	for i := 0; i <= 4; i++ {
		tr.ObserveRestarts("w", "n/new", start.Add(time.Duration(i+4)*30*time.Minute), i)
	}
	if est, ok := tr.Worst("w", start.Add(255*time.Minute)); !ok || est.Mode != ModeRecurrentFailure {
		t.Errorf("estimate = %+v, %v", est, ok)
	}
}

func TestTracker_FailureRecorderAndRestore(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	recorded := map[string][]time.Time{}
	tr := NewTracker()
	tr.SetFailureRecorder(func(workload string, at time.Time) {
		recorded[workload] = append(recorded[workload], at)
	})
	tr.ObserveRestarts("w", "n/p", start, 0)
	tr.ObserveRestarts("w", "n/p", start.Add(time.Minute), 1)
	if len(recorded["w"]) != 1 {
		t.Fatalf("recorded = %v", recorded)
	}

	var times []time.Time
	for i := 0; i < 7; i++ {
		times = append(times, start.Add(time.Duration(i)*30*time.Minute))
	}
	restored := NewTracker()
	restored.RestoreFailures("w", times)
	if est, ok := restored.Worst("w", start.Add(195*time.Minute)); !ok || est.Mode != ModeRecurrentFailure {
		t.Errorf("estimate after restore = %+v, %v", est, ok)
	}
}

func TestRecurrenceWarns(t *testing.T) {
	interval := 30 * time.Minute
	tests := []struct {
		name      string
		remaining time.Duration
		want      bool
	}{
		{"just after a failure", 29 * time.Minute, false},
		{"first half", 16 * time.Minute, false},
		{"half way", 15 * time.Minute, true},
		{"close", 2 * time.Minute, true},
		{"due", 0, false},
	}
	for _, tc := range tests {
		if got := recurrenceWarns(tc.remaining, interval); got != tc.want {
			t.Errorf("%s: recurrenceWarns(%v) = %v, want %v", tc.name, tc.remaining, got, tc.want)
		}
	}
}

func TestTracker_RecurrenceSilentAfterFailureAndWhenOverdue(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	for i := 0; i <= 7; i++ {
		tr.ObserveRestarts("w", "n/p", start.Add(time.Duration(i)*30*time.Minute), i)
	}
	for _, at := range []time.Duration{212 * time.Minute, 241 * time.Minute} {
		if est, ok := tr.Worst("w", start.Add(at)); ok && est.Mode == ModeRecurrentFailure {
			t.Errorf("at +%v the rhythm must stay silent, got %+v", at, est)
		}
	}
}

// Restarts of shop-api on 2026-12-21 from 15:12Z, in minutes: bursts two
// minutes apart, hours between bursts. No date can be told from them.
func TestTracker_CrashBurstsAreNotForecast(t *testing.T) {
	start := time.Date(2026, 12, 21, 15, 12, 0, 0, time.UTC)
	tr := NewTracker()
	tr.ObserveRestarts("w", "n/p", start.Add(-time.Minute), 0)
	for i, minute := range []int{0, 2, 4, 100, 102, 104, 156, 158, 160, 412, 464, 466, 548, 550} {
		at := start.Add(time.Duration(minute) * time.Minute)
		tr.ObserveRestarts("w", "n/p", at, i+1)
		if est, ok := tr.Worst("w", at.Add(15*time.Second)); ok && est.Mode == ModeRecurrentFailure {
			t.Errorf("at +%d min: forecast %+v, want none", minute, est)
		}
	}
}

func TestTracker_RhythmNamesTheIntervalItsDateUses(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	tr.RestoreFailures("w", failuresEvery(start, 30*time.Minute, 30*time.Minute, 300*time.Minute, 30*time.Minute, 30*time.Minute, 30*time.Minute))

	est, ok := tr.Worst("w", start.Add(470*time.Minute))

	if !ok || est.Interval != 30*time.Minute || est.ETF != 10*time.Minute {
		t.Errorf("estimate = %+v, %v, want 10 min left of a 30 min rhythm", est, ok)
	}
	if est, ok := tr.Worst("w", start.Add(455*time.Minute)); ok {
		t.Errorf("forecast %+v in the first half of the interval", est)
	}
}
