package failuremodes

import (
	"hash/fnv"
	"math"
	"math/rand"
	"sort"
	"time"
)

// ModeOOMLoop is a workload OOM killed repeatedly with similar memory curves.
// It reports an action, not a time: raise the limit, or fix a leak.
const ModeOOMLoop Mode = "oom_loop"

// Verdicts of the OOM loop analysis.
const (
	VerdictUndersized = "undersized"
	VerdictLeak       = "leak"
	VerdictUnknown    = "unknown"
)

// The method frozen in the pre-registered test of the OOM loop.
const (
	oomLoopKills          = 3
	oomLoopWindow         = 24 * time.Hour
	oomLoopMinSamples     = 6
	oomLoopSimilar        = 0.10
	oomLoopRMSERatio      = 0.7
	oomLoopLeakTauFactor  = 2.0
	oomLoopBootstrap      = 200
	oomLoopUncertain      = 0.50
	oomLoopHeadroom       = 1.25
	oomLoopRound          = 16 * 1024 * 1024
	oomLoopTauGridPoints  = 40
	oomLoopTauMin         = 30.0   // seconds
	oomLoopTauMax         = 7200.0 // seconds
	oomLoopBootstrapLow   = 0.1
	oomLoopBootstrapHigh  = 0.9
	oomLoopUrgencyOverOOM = time.Second
)

// OOMLoop is the answer of the analysis for one workload.
type OOMLoop struct {
	Verdict string
	// Plateau is the usage the curves level off at, for an undersized limit.
	Plateau float64
	// RecommendedLimit is the limit to set, in bytes, for an undersized limit.
	RecommendedLimit float64
	Limit            float64
	Kills            int
	// Rate is the growth of a leak, in bytes per second.
	Rate float64
}

type fitPoint struct{ age, usage float64 }

// analyzeOOMLoop applies the frozen method to the incarnations of a workload:
// the last oomLoopKills OOM-killed incarnations started within oomLoopWindow of
// now. ok is false when there is no loop. seed fixes the bootstrap.
func analyzeOOMLoop(incarnations []Incarnation, now time.Time, seed int64) (OOMLoop, bool) {
	var killed []Incarnation
	for _, in := range incarnations {
		if in.OOM && now.Sub(in.Start) <= oomLoopWindow && len(in.Points) > 0 {
			killed = append(killed, in)
		}
	}
	if len(killed) < oomLoopKills {
		return OOMLoop{}, false
	}
	killed = killed[len(killed)-oomLoopKills:]
	limit := killed[len(killed)-1].Points[len(killed[len(killed)-1].Points)-1].Capacity
	result := OOMLoop{Verdict: VerdictUnknown, Limit: limit, Kills: len(killed)}
	if limit <= 0 || medianLen(killed) < oomLoopMinSamples || !similarCurves(killed, limit) {
		return result, true
	}
	var pts []fitPoint
	for _, in := range killed {
		for _, p := range in.Points {
			pts = append(pts, fitPoint{p.Age.Seconds(), p.Usage})
		}
	}
	slope, _, linRMSE, ok := linearFit(pts)
	c, b, tau, satRMSE, satOK := saturatingFit(pts)
	if !ok || !satOK {
		return result, true
	}
	maxAge := 0.0
	for _, p := range pts {
		maxAge = math.Max(maxAge, p.age)
	}
	// Leak first: the best curve has no bend over the span observed.
	if tau > oomLoopLeakTauFactor*maxAge && slope > 0 {
		result.Verdict, result.Rate = VerdictLeak, slope
		return result, true
	}
	if c <= limit || satRMSE > oomLoopRMSERatio*linRMSE {
		return result, true
	}
	if plateauUncertain(pts, c, b, tau, limit, seed) {
		return result, true
	}
	result.Verdict, result.Plateau = VerdictUndersized, c
	result.RecommendedLimit = math.Ceil(c*oomLoopHeadroom/oomLoopRound) * oomLoopRound
	return result, true
}

func medianLen(incarnations []Incarnation) int {
	n := make([]int, len(incarnations))
	for i, in := range incarnations {
		n[i] = len(in.Points)
	}
	sort.Ints(n)
	return n[len(n)/2]
}

// similarCurves reports whether every pair stays within oomLoopSimilar of the
// limit of each other at the same ages, over their common span.
func similarCurves(incarnations []Incarnation, limit float64) bool {
	for i, a := range incarnations {
		for j, b := range incarnations {
			if i == j {
				continue
			}
			for _, p := range a.Points {
				if u, ok := usageAt(b, p.Age); ok && math.Abs(p.Usage-u) > oomLoopSimilar*limit {
					return false
				}
			}
		}
	}
	return true
}

// linearFit returns the least squares line usage = slope*age + intercept.
func linearFit(pts []fitPoint) (slope, intercept, rmse float64, ok bool) {
	n := float64(len(pts))
	var mx, my float64
	for _, p := range pts {
		mx += p.age
		my += p.usage
	}
	mx, my = mx/n, my/n
	var sxx, sxy float64
	for _, p := range pts {
		sxx += (p.age - mx) * (p.age - mx)
		sxy += (p.age - mx) * (p.usage - my)
	}
	if sxx == 0 {
		return 0, 0, 0, false
	}
	slope = sxy / sxx
	intercept = my - slope*mx
	for _, p := range pts {
		d := p.usage - (slope*p.age + intercept)
		rmse += d * d
	}
	return slope, intercept, math.Sqrt(rmse / n), true
}

// saturatingFit returns the best c, b and tau of usage = c - b*exp(-age/tau),
// tau searched on a log grid; for each tau the fit is linear in c and b.
func saturatingFit(pts []fitPoint) (c, b, tau, rmse float64, ok bool) {
	ratio := oomLoopTauMax / oomLoopTauMin
	for i := 0; i < oomLoopTauGridPoints; i++ {
		t := oomLoopTauMin * math.Pow(ratio, float64(i)/float64(oomLoopTauGridPoints-1))
		xs := make([]fitPoint, len(pts))
		for k, p := range pts {
			xs[k] = fitPoint{math.Exp(-p.age / t), p.usage}
		}
		slope, intercept, r, fit := linearFit(xs)
		if !fit {
			continue
		}
		if !ok || r < rmse {
			c, b, tau, rmse, ok = intercept, -slope, t, r, true
		}
	}
	return c, b, tau, rmse, ok
}

// plateauUncertain reports whether the 10-90 % bootstrap interval of the
// plateau is wider than oomLoopUncertain of the limit.
func plateauUncertain(pts []fitPoint, c, b, tau, limit float64, seed int64) bool {
	resid := make([]float64, len(pts))
	for i, p := range pts {
		resid[i] = p.usage - (c - b*math.Exp(-p.age/tau))
	}
	rng := rand.New(rand.NewSource(seed))
	var plateaus []float64
	for i := 0; i < oomLoopBootstrap; i++ {
		boot := make([]fitPoint, len(pts))
		for k, p := range pts {
			boot[k] = fitPoint{p.age, c - b*math.Exp(-p.age/tau) + resid[rng.Intn(len(resid))]}
		}
		if bc, _, _, _, ok := saturatingFit(boot); ok {
			plateaus = append(plateaus, bc)
		}
	}
	if len(plateaus) == 0 {
		return true
	}
	sort.Float64s(plateaus)
	lo := plateaus[int(oomLoopBootstrapLow*float64(len(plateaus)))]
	hi := plateaus[int(oomLoopBootstrapHigh*float64(len(plateaus)))-1]
	return hi-lo > oomLoopUncertain*limit
}

// workloadSeed fixes the bootstrap of a workload: a hash of its name.
func workloadSeed(workload string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(workload))
	return int64(h.Sum64() >> 1)
}
