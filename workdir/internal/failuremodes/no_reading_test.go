package failuremodes

import (
	"testing"
	"time"
)

// leak-orders, 2026-12-20: OOM kill at 10:32Z at 98 % of its limit, then an
// image pull back-off until 11:30Z. The pod had a restart count but no memory
// reading, and its deadline stayed on display for the whole hour.
func TestTracker_ForecastEndsWithTheReadings(t *testing.T) {
	// Arrange
	const limit = 256.0
	const workload, pod = "demo-shop/Deployment/leak-orders", "demo-shop/leak-orders-1"
	at := time.Date(2026, 12, 20, 10, 6, 0, 0, time.UTC)
	tr := NewTracker()
	for usage := 41.0; usage < 0.98*limit; usage += 4.3 {
		at = at.Add(30 * time.Second)
		tr.Observe(workload, pod, at, usage, limit, 101)
	}
	if est, ok := tr.Worst(workload, at); !ok || est.Mode != ModeSaturation {
		t.Fatalf("before the kill: %+v, %v, want saturation", est, ok)
	}
	last := at

	// Act: the kubelet still reports the restart count, not the memory.
	for at.Sub(last) <= estimateMaxAge {
		at = at.Add(30 * time.Second)
		tr.ObserveRestarts(workload, pod, at, 101)
	}

	// Assert
	if est, ok := tr.Worst(workload, at); ok {
		t.Errorf("%v after the last memory reading: %+v, want no forecast", at.Sub(last), est)
	}
	if got := tr.Closest(at, 5); len(got) != 0 {
		t.Errorf("closest pods = %+v, want none without a recent reading", got)
	}
}
