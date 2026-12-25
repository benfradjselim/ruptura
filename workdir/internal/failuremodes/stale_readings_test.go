package failuremodes

import (
	"testing"
	"time"
)

// Readings of accel-leak on 2026-12-22 from 04:57:30Z, every 30 s, in MiB. The
// restart count grows at 04:58:00, while 236.2 and 241.8 still come from the
// killed container. The next OOM kill is at 05:20Z.
var accelLeakCycle = []float64{
	236.2, 236.2, 241.8, 5.6, 7.7, 7.7, 10.7, 10.7, 14.7, 14.7, 19.7, 19.7,
	25.7, 25.7, 32.7, 32.7, 40.7, 40.7, 40.7, 49.8, 59.8, 59.8, 59.8, 70.8,
	70.8, 82.8, 95.9, 95.9, 95.9, 109.9, 109.9, 124.9, 141.0, 141.0, 158.0,
	158.0, 158.0, 176.0, 195.1, 195.1, 215.1, 215.1, 236.2, 236.2, 241.8,
}

func TestSaturation_IgnoresOldContainerReadingsAfterRestart(t *testing.T) {
	start := time.Date(2026, 12, 22, 4, 57, 30, 0, time.UTC)
	e := NewSaturation()
	var first time.Time
	for i, usage := range accelLeakCycle {
		at, restarts := start.Add(time.Duration(i)*30*time.Second), 268
		if i == 0 {
			restarts = 267
		}
		if _, ok := e.Observe(at, usage*mib, 256*mib, restarts); ok && first.IsZero() {
			first = at
		}
	}
	if want := time.Date(2026, 12, 22, 5, 10, 0, 0, time.UTC); first.IsZero() || first.After(want) {
		t.Fatalf("first forecast at %v, want by %v", first, want)
	}
}

func TestSaturation_KeepsReadingsOfContainerStartingHigh(t *testing.T) {
	e := NewSaturation()
	e.Observe(t0, 900, 1000, 0)
	for i := 1; i <= 10; i++ {
		e.Observe(t0.Add(time.Duration(i)*30*time.Second), 700+float64(i), 1000, 1)
	}
	if len(e.points) != 10 {
		t.Fatalf("points = %d, want the 10 readings since the restart", len(e.points))
	}
}

func TestSaturation_KeepsReadingsWhenUsageFallsLongAfterRestart(t *testing.T) {
	e := NewSaturation()
	e.Observe(t0, 900, 1000, 0)
	for i := 1; i <= 10; i++ {
		e.Observe(t0.Add(time.Duration(i)*30*time.Second), 700, 1000, 1)
	}
	e.Observe(t0.Add(6*time.Minute), 100, 1000, 1)
	if len(e.points) != 11 {
		t.Fatalf("points = %d, want 11: a late fall belongs to the running container", len(e.points))
	}
}
