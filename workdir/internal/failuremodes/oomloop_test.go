package failuremodes

import (
	"math"
	"math/rand"
	"testing"
	"time"
)

// Synthetic incarnations as in the frozen power study: a sample every 62 s,
// the first 25 to 40 s after start, 5 % missing, noise at noiseShare of the
// limit, killed when the curve reaches the limit.
const loopLimit = 128 * mib

func saturatingCurve(plateau float64, tau time.Duration) func(time.Duration) float64 {
	return func(a time.Duration) float64 { return plateau * (1 - math.Exp(-a.Seconds()/tau.Seconds())) }
}

func linearCurve(mibPerMinute float64) func(time.Duration) float64 {
	return func(a time.Duration) float64 { return mibPerMinute * mib * a.Minutes() }
}

func syntheticIncarnation(rng *rand.Rand, start time.Time, curve func(time.Duration) float64, noiseShare float64) Incarnation {
	in := Incarnation{Start: start, Pod: "n/p", OOM: true}
	for age := time.Duration(25+rng.Intn(16)) * time.Second; ; age += 62 * time.Second {
		u := curve(age)
		if u >= loopLimit {
			break
		}
		if rng.Float64() < 0.05 {
			continue
		}
		in.Points = append(in.Points, YoungPoint{Age: age, Usage: u + rng.NormFloat64()*noiseShare*loopLimit, Capacity: loopLimit})
	}
	if len(in.Points) > 0 {
		in.last = start.Add(in.Points[len(in.Points)-1].Age)
		in.ended = in.last
	}
	return in
}

func loopOf(seed int64, curve func(time.Duration) float64, noiseShare float64) []Incarnation {
	rng := rand.New(rand.NewSource(seed))
	var out []Incarnation
	start := youngT0
	for i := 0; i < 3; i++ {
		in := syntheticIncarnation(rng, start, curve, noiseShare)
		out = append(out, in)
		start = in.last.Add(2 * time.Minute)
	}
	return out
}

func analyzeAt(incs []Incarnation) (OOMLoop, bool) {
	return analyzeOOMLoop(incs, incs[len(incs)-1].last.Add(time.Minute), 42)
}

// W1: an incarnation of 25 min is kept whole up to its kill, and an OOM report
// marks the latest filed incarnation of the pod only shortly after it ended.
func TestOOMLoopRecordingAndMarking(t *testing.T) {
	tr := NewTracker()
	w, pod := "shop/Deployment/api", "shop/api-1"
	start := youngT0
	for age := 30 * time.Second; age <= 25*time.Minute; age += 62 * time.Second {
		tr.ObserveYoung(w, pod, start.Add(age), start, float64(age/time.Second)*mib/10, loopLimit)
	}
	cur, _, _ := tr.YoungInputs(w, pod)
	if n := len(cur.Points); n < 24 || cur.Points[n-1].Age < 24*time.Minute {
		t.Fatalf("25 min incarnation kept as %d points, last age %v", n, cur.Points[n-1].Age)
	}
	lastSample := start.Add(cur.Points[len(cur.Points)-1].Age)
	next := lastSample.Add(time.Minute)
	tr.ObserveYoung(w, pod, next.Add(30*time.Second), next, 1*mib, loopLimit)
	tr.ObserveOOM(w, pod, true, lastSample.Add(10*time.Minute)) // too late: not this incarnation
	if _, prev, _ := tr.YoungInputs(w, pod); len(prev) != 1 || prev[0].OOM {
		t.Fatalf("a late OOM report marked the incarnation: %+v", prev)
	}
	tr.ObserveOOM(w, pod, true, lastSample.Add(2*time.Minute))
	if _, prev, _ := tr.YoungInputs(w, pod); !prev[0].OOM || len(prev[0].Points) != len(cur.Points) {
		t.Fatalf("OOM not marked, or curve cut: %+v", prev[0])
	}
}

// W2: similar curves are judged similar; one curve off by more than 10 % of
// the limit is not; a median below 6 samples gives unknown.
func TestOOMLoopSimilarityAndSamples(t *testing.T) {
	incs := loopOf(1, saturatingCurve(1.35*loopLimit, 7*time.Minute), 0.02)
	if !similarCurves(incs, loopLimit) {
		t.Fatal("matching curves judged dissimilar")
	}
	shifted := append([]Incarnation(nil), incs...)
	shifted[1] = syntheticIncarnation(rand.New(rand.NewSource(9)), incs[1].Start, func(a time.Duration) float64 {
		return saturatingCurve(1.35*loopLimit, 7*time.Minute)(a) + 0.2*loopLimit
	}, 0.02)
	if similarCurves(shifted, loopLimit) {
		t.Fatal("a curve 20 % of the limit off judged similar")
	}
	if r, ok := analyzeAt(shifted); !ok || r.Verdict != VerdictUnknown {
		t.Fatalf("dissimilar loop: %+v", r)
	}
	fast := loopOf(2, linearCurve(40), 0.02) // killed in about 3 min: 2 or 3 samples
	if medianLen(fast) >= oomLoopMinSamples {
		t.Fatalf("fast loop has a median of %d samples", medianLen(fast))
	}
	if r, ok := analyzeAt(fast); !ok || r.Verdict != VerdictUnknown {
		t.Fatalf("fast loop: %+v", r)
	}
	if _, ok := analyzeAt(incs[:2]); ok {
		t.Fatal("two kills reported as a loop")
	}
}

// W3: inside the scope, a plateau gives undersized with the plateau within
// 10 %, a limit rounded up to 16 MiB; a line gives leak.
func TestOOMLoopShape(t *testing.T) {
	plateau := 1.35 * loopLimit
	r, ok := analyzeAt(loopOf(3, saturatingCurve(plateau, 7*time.Minute), 0.02))
	if !ok || r.Verdict != VerdictUndersized {
		t.Fatalf("plateau loop: %+v", r)
	}
	if math.Abs(r.Plateau-plateau) > 0.10*plateau {
		t.Fatalf("plateau %.0f MiB, true %.0f MiB", r.Plateau/mib, plateau/mib)
	}
	if math.Mod(r.RecommendedLimit, oomLoopRound) != 0 || r.RecommendedLimit < r.Plateau*oomLoopHeadroom {
		t.Fatalf("recommended limit %.0f MiB for a plateau of %.0f MiB", r.RecommendedLimit/mib, r.Plateau/mib)
	}
	r, ok = analyzeAt(loopOf(4, linearCurve(8), 0.02))
	if !ok || r.Verdict != VerdictLeak || r.RecommendedLimit != 0 || r.Rate <= 0 {
		t.Fatalf("leak loop: %+v", r)
	}
}

// W4: a plateau far above the limit, seen on few noisy samples, gives unknown.
func TestOOMLoopUncertainPlateau(t *testing.T) {
	r, ok := analyzeAt(loopOf(5, saturatingCurve(1.8*loopLimit, 8*time.Minute), 0.08))
	if !ok || r.Verdict == VerdictUndersized {
		t.Fatalf("uncertain plateau answered: %+v", r)
	}
}

// An unknown verdict is not shown; the flag off shows nothing.
func TestOOMLoopShown(t *testing.T) {
	tr := NewTracker()
	w := "shop/Deployment/api"
	for _, in := range loopOf(3, saturatingCurve(1.35*loopLimit, 7*time.Minute), 0.02) {
		in.Pod = "shop/api-1"
		tr.young.previous[w] = append(tr.young.previous[w], in)
	}
	last := tr.young.previous[w][2].last
	tr.young.previous[w][2].OOM = false
	tr.SetOOMLoop(true)
	tr.young.markOOM(w, "shop/api-1", last.Add(time.Minute))
	if est, ok := tr.Worst(w, last.Add(2*time.Minute)); !ok || est.Mode != ModeOOMLoop || est.Loop.Verdict != VerdictUndersized {
		t.Fatalf("loop not shown: %+v", est)
	}
	if _, ok := tr.Worst(w, last.Add(oomRecentWindow+time.Minute)); ok {
		t.Fatal("loop shown after the last kill aged out")
	}
	tr.SetOOMLoop(false)
	if est, ok := tr.Worst(w, last.Add(2*time.Minute)); ok && est.Mode == ModeOOMLoop {
		t.Fatal("loop shown with the flag off")
	}
}
