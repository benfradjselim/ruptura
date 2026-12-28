package failuremodes

import (
	"testing"
	"time"
)

// oomLoop records 7 failures every 21 min on pod n/p of workload w, the last of
// them an OOM kill, and returns the time of the last failure.
func oomLoop(tr *Tracker, start time.Time) time.Time {
	var last time.Time
	for i := 0; i <= 7; i++ {
		last = start.Add(time.Duration(i) * 21 * time.Minute)
		tr.ObserveRestarts("w", "n/p", last, i)
	}
	tr.pods["n/p"].lastOOM = true
	return last
}

// leaking gives pod n/p of workload w a fresh saturation forecast.
func leaking(tr *Tracker, now time.Time, etf time.Duration) {
	state := tr.podLocked("w", "n/p")
	state.estimate = Estimate{Mode: ModeSaturation, Pod: "n/p", ETF: etf, ETFEarly: etf - 5*time.Minute, ETFLate: etf + 5*time.Minute, Confidence: 0.7, Usage: 0.8}
	state.valid, state.seen, state.read = true, now, now
}

func TestTracker_OOMLoopOnALeakNamesTheLeak(t *testing.T) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	now := oomLoop(tr, start).Add(13 * time.Minute)
	leaking(tr, now, 25*time.Minute)

	est, ok := tr.Worst("w", now)

	if !ok || est.Mode != ModeSaturation || !est.LeakLoop() {
		t.Fatalf("estimate = %+v, %v, want one saturation forecast joined with the OOM rhythm", est, ok)
	}
	if est.ETF != 8*time.Minute || est.Failures != 7 || est.Interval != 21*time.Minute || est.Usage != 0.8 {
		t.Errorf("estimate = %+v, want the next kill in 8 min, 7 failures every 21 min, usage 0.8", est)
	}
	if !est.ByRhythm {
		t.Errorf("the 8 min date comes from the OOM rhythm, ByRhythm is false")
	}
	if est.ETFEarly > est.ETF || est.ETFLate < est.ETF {
		t.Errorf("bounds %v..%v do not hold the date %v", est.ETFEarly, est.ETFLate, est.ETF)
	}
}

func TestTracker_OOMLoopWithoutLeakStaysRecurrent(t *testing.T) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	now := oomLoop(tr, start).Add(13 * time.Minute)

	est, ok := tr.Worst("w", now)

	if !ok || est.Mode != ModeRecurrentFailure || est.Reason != OOMReason || est.LeakLoop() {
		t.Errorf("estimate = %+v, %v, want a recurrent OOM failure", est, ok)
	}
}

func TestTracker_LeakWithoutCrashStaysSaturation(t *testing.T) {
	now := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	leaking(tr, now, 25*time.Minute)

	est, ok := tr.Worst("w", now)

	if !ok || est.Mode != ModeSaturation || est.LeakLoop() || est.ETF != 25*time.Minute {
		t.Errorf("estimate = %+v, %v, want the plain saturation forecast", est, ok)
	}
}

func TestTracker_CrashesNotFromOOMStayRecurrent(t *testing.T) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	now := oomLoop(tr, start).Add(13 * time.Minute)
	tr.pods["n/p"].lastOOM = false
	leaking(tr, now, 25*time.Minute)

	est, ok := tr.Worst("w", now)

	if !ok || est.Mode != ModeRecurrentFailure || est.LeakLoop() {
		t.Errorf("estimate = %+v, %v, want the recurrent failure: the crashes are not OOM kills", est, ok)
	}
}

func TestLeakLoop_KeepsInputsAndTakesTheEarlierDate(t *testing.T) {
	saturation := Estimate{Mode: ModeSaturation, ETF: 5 * time.Minute, Confidence: 0.9}
	rhythm := Estimate{Mode: ModeRecurrentFailure, ETF: 10 * time.Minute, Confidence: 0.6, Interval: 21 * time.Minute, Failures: 9}

	got := leakLoop(saturation, rhythm)

	if got.ETF != 5*time.Minute || got.ByRhythm || got.Confidence != 0.9 || got.Failures != 9 || got.Reason != OOMReason {
		t.Errorf("joined = %+v", got)
	}
	if saturation.Reason != "" || saturation.Failures != 0 {
		t.Errorf("leakLoop changed its argument: %+v", saturation)
	}
}

func TestTracker_LeakLoopKeepsAnotherCauseOfTheSameUrgency(t *testing.T) {
	start := time.Date(2026, 12, 19, 0, 0, 0, 0, time.UTC)
	tr := NewTracker()
	now := oomLoop(tr, start).Add(13 * time.Minute)
	leaking(tr, now, 25*time.Minute)
	state := tr.pods["n/p"]
	state.condEstimate = Estimate{Mode: ModeMemoryBeyondUsual, Pod: "n/p", ETF: 8 * time.Minute, Confidence: 0.6}
	state.condValid, state.condSeen = true, now

	est, ok := tr.Worst("w", now)

	if !ok || est.Mode != ModeMemoryBeyondUsual {
		t.Errorf("estimate = %+v, %v, want the memory forecast that came first at the same urgency", est, ok)
	}
}
