package failuremodes

import (
	"testing"
	"time"
)

var youngT0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

// W1: a pod 60 s old with 3 samples gives the detector its container start
// time and the samples of this incarnation, with their age since start.
func TestYoungInputsCurrentIncarnation(t *testing.T) {
	tr := NewTracker()
	for i, sec := range []int{20, 40, 60} {
		tr.ObserveYoung("shop/Deployment/api", "shop/api-1", youngT0.Add(time.Duration(sec)*time.Second), youngT0, float64(10+i)*mib, 128*mib)
	}
	cur, _, ok := tr.YoungInputs("shop/Deployment/api", "shop/api-1")
	if !ok || !cur.Start.Equal(youngT0) || len(cur.Points) != 3 {
		t.Fatalf("current = %+v, ok %v", cur, ok)
	}
	if p := cur.Points[2]; p.Age != 60*time.Second || p.Usage != 12*mib || p.Capacity != 128*mib {
		t.Fatalf("last point = %+v", p)
	}
}

// W2: previous incarnations are kept per workload, so a restarted container
// and a new pod of the same workload both see the earlier curve.
func TestYoungInputsPreviousIncarnations(t *testing.T) {
	tr := NewTracker()
	w := "shop/Deployment/api"
	first, second := youngT0, youngT0.Add(4*time.Minute)
	tr.ObserveYoung(w, "shop/api-1", first.Add(30*time.Second), first, 20*mib, 128*mib)
	tr.ObserveYoung(w, "shop/api-1", first.Add(90*time.Second), first, 60*mib, 128*mib)
	// The container restarts: a new start time in the same pod.
	tr.ObserveYoung(w, "shop/api-1", second.Add(30*time.Second), second, 20*mib, 128*mib)

	cur, prev, ok := tr.YoungInputs(w, "shop/api-1")
	if !ok || !cur.Start.Equal(second) || len(cur.Points) != 1 {
		t.Fatalf("current = %+v", cur)
	}
	if len(prev) != 1 || !prev[0].Start.Equal(first) || len(prev[0].Points) != 2 {
		t.Fatalf("previous = %+v", prev)
	}
	// A new pod of the same workload sees the same history.
	tr.ObserveYoung(w, "shop/api-2", second.Add(40*time.Second), second.Add(10*time.Second), 5*mib, 128*mib)
	if _, prev2, ok := tr.YoungInputs(w, "shop/api-2"); !ok || len(prev2) != 1 {
		t.Fatalf("new pod previous = %+v", prev2)
	}
	// Another workload sees none.
	tr.ObserveYoung("shop/Deployment/web", "shop/web-1", second.Add(30*time.Second), second, 5*mib, 128*mib)
	if _, prev3, _ := tr.YoungInputs("shop/Deployment/web", "shop/web-1"); len(prev3) != 0 {
		t.Fatalf("other workload previous = %+v", prev3)
	}
}

// The engine polls every 30 s while Prometheus has a sample about every 62 s:
// the same sample read twice is one point.
func TestYoungInputsDropsRepeatedSamples(t *testing.T) {
	tr := NewTracker()
	at := youngT0.Add(30 * time.Second)
	tr.ObserveYoung("w", "p", at, youngT0, 1*mib, 128*mib)
	tr.ObserveYoung("w", "p", at, youngT0, 1*mib, 128*mib)
	if cur, _, _ := tr.YoungInputs("w", "p"); len(cur.Points) != 1 {
		t.Fatalf("points = %+v", cur.Points)
	}
}

// The young part of a curve is what the young path reads, and at most
// youngMaxIncarnations are kept per workload, the most recent.
func TestYoungInputsBounds(t *testing.T) {
	tr := NewTracker()
	start := youngT0
	// The whole curve is kept (for the OOM loop analysis); the young-pod path
	// reads only its first saturationMinSpan (youngPart).
	tr.ObserveYoung("w", "p", start.Add(saturationMinSpan+time.Minute), start, 1*mib, 128*mib)
	cur, _, _ := tr.YoungInputs("w", "p")
	if len(cur.Points) != 1 || len(youngPart(cur).Points) != 0 {
		t.Fatalf("whole curve %d points, young part %d", len(cur.Points), len(youngPart(cur).Points))
	}
	for i := 0; i < youngMaxIncarnations+3; i++ {
		s := youngT0.Add(time.Duration(i) * 5 * time.Minute)
		tr.ObserveYoung("w", "p", s.Add(30*time.Second), s, 1*mib, 128*mib)
	}
	_, prev, _ := tr.YoungInputs("w", "p")
	if len(prev) != youngMaxIncarnations {
		t.Fatalf("kept %d incarnations", len(prev))
	}
	if last := prev[len(prev)-1].Start; !last.Equal(youngT0.Add(time.Duration(youngMaxIncarnations+1) * 5 * time.Minute)) {
		t.Fatalf("most recent previous starts %v", last)
	}
}

// A pod gone past the cutoff files its incarnation under the workload; history
// older than youngHistoryTTL is dropped.
func TestYoungPrune(t *testing.T) {
	tr := NewTracker()
	tr.ObserveYoung("w", "p", youngT0.Add(30*time.Second), youngT0, 1*mib, 128*mib)
	tr.Prune(youngT0.Add(time.Hour))
	if _, prev, ok := tr.YoungInputs("w", "p"); ok || len(prev) != 1 {
		t.Fatalf("after pod prune: ok %v previous %+v", ok, prev)
	}
	tr.Prune(youngT0.Add(youngHistoryTTL + time.Hour))
	if _, prev, _ := tr.YoungInputs("w", "p"); len(prev) != 0 {
		t.Fatalf("history kept past its TTL: %+v", prev)
	}
}
