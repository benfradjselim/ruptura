package failuremodes

import (
	"testing"
	"time"
)

// W1: forecasts are ordered by time to failure, higher confidence first on a tie.
func TestEarliestFirst(t *testing.T) {
	got := earliestFirst([]Estimate{
		{Mode: ModeRecurrentFailure, ETF: 10 * time.Minute, Confidence: 0.5},
		{Mode: ModeSaturation, ETF: 5 * time.Minute, Confidence: 0.6},
		{Mode: ModeReleaseRegression, ETF: 10 * time.Minute, Confidence: 0.9},
	})
	want := []Mode{ModeSaturation, ModeReleaseRegression, ModeRecurrentFailure}
	for i, m := range want {
		if got[i].Mode != m {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
}

// W1: the tracker lists a forecast even when Worst would show a detection,
// and lists no detection as a forecast.
func TestForecastsBesideDetection(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	tr := NewTracker()
	const limit = 256 * mib
	for i := 0; i <= 40; i++ {
		at := now.Add(time.Duration(i-40) * 30 * time.Second)
		tr.Observe("w", "n/p", at, limit*(0.4+0.4*float64(i)/40), limit, 0)
	}
	tr.ObserveRestarts("w", "n/p", now.Add(-2*time.Minute), 1)
	tr.ObserveRestarts("w", "n/p", now.Add(-time.Minute), 2)
	tr.ObserveOOM("w", "n/p", true, now.Add(-time.Minute))
	forecasts := tr.Forecasts("w", now)
	if len(forecasts) != 1 || forecasts[0].Mode != ModeSaturation || forecasts[0].ETF <= 0 {
		t.Fatalf("forecasts = %+v", forecasts)
	}
	for _, f := range forecasts {
		if !f.Mode.Forecast() {
			t.Fatalf("a detection listed as a forecast: %+v", f)
		}
	}
	if worst, ok := tr.Worst("w", now); !ok || worst.Mode != forecasts[0].Mode {
		t.Fatalf("Worst changed: %+v", worst)
	}
}
