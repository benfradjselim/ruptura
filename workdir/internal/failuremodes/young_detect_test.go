package failuremodes

import (
	"testing"
	"time"
)

// youngCurve builds an incarnation sampled every step from age step to last, with
// usage(age) in bytes.
func youngCurve(start time.Time, step, last time.Duration, usage func(time.Duration) float64) Incarnation {
	in := Incarnation{Start: start}
	for age := step; age <= last; age += step {
		in.Points = append(in.Points, YoungPoint{Age: age, Usage: usage(age), Capacity: 128 * mib})
	}
	return in
}

// leak grows from 20 MiB to the 128 MiB limit at kill.
func leak(kill time.Duration) func(time.Duration) float64 {
	return func(age time.Duration) float64 { return 20*mib + 108*mib*float64(age)/float64(kill) }
}

// plateau rises to share of the limit in 2 minutes, then stays flat.
func plateau(share float64) func(time.Duration) float64 {
	return func(age time.Duration) float64 {
		if age >= 2*time.Minute {
			return share * 128 * mib
		}
		return 20*mib + (share*128*mib-20*mib)*float64(age)/float64(2*time.Minute)
	}
}

func TestYoungEstimate(t *testing.T) {
	step := time.Minute
	for _, tc := range []struct {
		name     string
		previous []Incarnation
		current  Incarnation
		warn     bool
		etf      time.Duration // expected, when warn
	}{
		{"repeated 5 min leak", []Incarnation{youngCurve(youngT0, step, 4*time.Minute, leak(5*time.Minute))},
			youngCurve(youngT0, step, 2*time.Minute, leak(5*time.Minute)), true, 3 * time.Minute},
		{"repeated 8 min leak, two previous", []Incarnation{youngCurve(youngT0, step, 7*time.Minute, leak(8*time.Minute)), youngCurve(youngT0, step, 7*time.Minute, leak(8*time.Minute))},
			youngCurve(youngT0, step, 3*time.Minute, leak(8*time.Minute)), true, 5 * time.Minute},
		{"no previous incarnation", nil, youngCurve(youngT0, step, 2*time.Minute, leak(5*time.Minute)), false, 0},
		{"one sample only", []Incarnation{youngCurve(youngT0, step, 4*time.Minute, leak(5*time.Minute))},
			youngCurve(youngT0, step, time.Minute, leak(5*time.Minute)), false, 0},
		{"warm-up plateau at 70 %", []Incarnation{youngCurve(youngT0, step, 10*time.Minute, plateau(0.70))},
			youngCurve(youngT0, step, 2*time.Minute, plateau(0.70)), false, 0},
		{"high plateau at 88 %", []Incarnation{youngCurve(youngT0, step, 10*time.Minute, plateau(0.88))},
			youngCurve(youngT0, step, 3*time.Minute, plateau(0.88)), false, 0},
		{"current does not follow the previous curve", []Incarnation{youngCurve(youngT0, step, 4*time.Minute, leak(5*time.Minute))},
			youngCurve(youngT0, step, 2*time.Minute, func(time.Duration) float64 { return 20 * mib }), false, 0},
		{"previous curve too slow to be young", []Incarnation{youngCurve(youngT0, step, 10*time.Minute, leak(60*time.Minute))},
			youngCurve(youngT0, step, 2*time.Minute, leak(60*time.Minute)), false, 0},
		{"current already past the predicted kill", []Incarnation{youngCurve(youngT0, step, 4*time.Minute, leak(5*time.Minute))},
			youngCurve(youngT0, step, 5*time.Minute, leak(5*time.Minute)), false, 0},
	} {
		est, ok := youngEstimate(tc.current, tc.previous)
		if ok != tc.warn {
			t.Errorf("%s: warn = %v, want %v (%+v)", tc.name, ok, tc.warn, est)
			continue
		}
		if !ok {
			continue
		}
		if d := est.ETF - tc.etf; d < -20*time.Second || d > 20*time.Second {
			t.Errorf("%s: ETF %v, want about %v", tc.name, est.ETF, tc.etf)
		}
		if est.Mode != ModeSaturation || est.Reason != YoungReason || est.Confidence <= 0 || est.Confidence > 1 {
			t.Errorf("%s: estimate = %+v", tc.name, est)
		}
	}
}

// The young estimate reaches the workload answer through the tracker.
func TestYoungEstimateThroughTracker(t *testing.T) {
	tr := NewTracker()
	tr.SetYoungPath(true)
	w, pod := "shop/Deployment/api", "shop/api-1"
	first, second := youngT0, youngT0.Add(6*time.Minute)
	for age := time.Minute; age <= 4*time.Minute; age += time.Minute {
		tr.ObserveYoung(w, pod, first.Add(age), first, leak(5*time.Minute)(age), 128*mib)
	}
	var now time.Time
	for age := time.Minute; age <= 2*time.Minute; age += time.Minute {
		now = second.Add(age)
		tr.ObserveYoung(w, pod, now, second, leak(5*time.Minute)(age), 128*mib)
	}
	est, ok := tr.Worst(w, now)
	if !ok || est.Reason != YoungReason || est.Pod != pod {
		t.Fatalf("estimate = %+v, ok %v", est, ok)
	}
}

// Off by default: the inputs are recorded, no estimate reaches Worst.
func TestYoungPathOffByDefault(t *testing.T) {
	tr := NewTracker()
	w, pod := "shop/Deployment/api", "shop/api-1"
	first, second := youngT0, youngT0.Add(6*time.Minute)
	for age := time.Minute; age <= 4*time.Minute; age += time.Minute {
		tr.ObserveYoung(w, pod, first.Add(age), first, leak(5*time.Minute)(age), 128*mib)
	}
	now := second.Add(2 * time.Minute)
	for age := time.Minute; age <= 2*time.Minute; age += time.Minute {
		tr.ObserveYoung(w, pod, second.Add(age), second, leak(5*time.Minute)(age), 128*mib)
	}
	if est, ok := tr.Worst(w, now); ok {
		t.Fatalf("estimate with the path off: %+v", est)
	}
	if _, prev, _ := tr.YoungInputs(w, pod); len(prev) != 1 {
		t.Fatalf("inputs not recorded with the path off: %d previous", len(prev))
	}
}
