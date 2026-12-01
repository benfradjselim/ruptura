package failuremodes

import (
	"sort"
	"time"
)

const (
	// YoungReason marks a saturation estimate from the young-pod path: the
	// pod follows the memory curve of earlier incarnations that hit the limit.
	YoungReason = "young"
	// youngMatchTolerance is how far, as a share of the limit, the current
	// curve may sit from an earlier one at the same age and still follow it.
	youngMatchTolerance = 0.10
	// youngMinMatched is how many current samples must lie on an earlier curve.
	youngMinMatched = 2
	// youngTailPoints is how many last samples of an earlier curve give the
	// growth extrapolated to the limit.
	youngTailPoints = 3
	// youngMaxKillAge bounds the predicted age at the limit: beyond it the
	// saturation detector, with its full history, takes over.
	youngMaxKillAge = 2 * saturationMinSpan
)

// youngEstimate predicts when the current incarnation reaches its limit from
// the earlier incarnations of the same workload whose curve it follows. With
// no such earlier curve it does not estimate: growth since start alone cannot
// tell a leak from a warm-up that levels off.
func youngEstimate(current Incarnation, previous []Incarnation) (Estimate, bool) {
	if len(current.Points) < youngMinMatched {
		return Estimate{}, false
	}
	now := current.Points[len(current.Points)-1]
	var kills []time.Duration
	for _, prev := range previous {
		kill, ok := killAge(prev)
		if !ok || !follows(current, prev) {
			continue
		}
		kills = append(kills, kill)
	}
	if len(kills) == 0 {
		return Estimate{}, false
	}
	sort.Slice(kills, func(i, j int) bool { return kills[i] < kills[j] })
	etf := kills[len(kills)/2] - now.Age
	if etf <= 0 {
		return Estimate{}, false
	}
	return Estimate{Mode: ModeSaturation, ETF: etf, ETFEarly: kills[0] - now.Age, ETFLate: kills[len(kills)-1] - now.Age,
		Confidence: float64(len(kills)) / float64(len(previous)), Usage: now.Usage / now.Capacity, Reason: YoungReason}, true
}

// killAge extrapolates the last samples of an incarnation to its limit.
func killAge(in Incarnation) (time.Duration, bool) {
	if len(in.Points) < youngTailPoints {
		return 0, false
	}
	tail := in.Points[len(in.Points)-youngTailPoints:]
	first, last := tail[0], tail[len(tail)-1]
	span := (last.Age - first.Age).Seconds()
	if span <= 0 || last.Capacity <= 0 {
		return 0, false
	}
	slope := (last.Usage - first.Usage) / span
	if slope <= 0 {
		return 0, false
	}
	kill := last.Age + time.Duration((last.Capacity-last.Usage)/slope*float64(time.Second))
	return kill, kill <= youngMaxKillAge
}

// follows reports whether the current samples lie on an earlier curve: at
// least youngMinMatched of them within its age range, and all of those within
// youngMatchTolerance of the limit from it.
func follows(current, prev Incarnation) bool {
	matched := 0
	for _, p := range current.Points {
		usage, ok := usageAt(prev, p.Age)
		if !ok {
			continue
		}
		if diff := p.Usage - usage; diff > youngMatchTolerance*p.Capacity || -diff > youngMatchTolerance*p.Capacity {
			return false
		}
		matched++
	}
	return matched >= youngMinMatched
}

// usageAt interpolates an incarnation's usage at an age inside its samples.
func usageAt(in Incarnation, age time.Duration) (float64, bool) {
	for i := 1; i < len(in.Points); i++ {
		a, b := in.Points[i-1], in.Points[i]
		if age < a.Age || age > b.Age {
			continue
		}
		if b.Age == a.Age {
			return b.Usage, true
		}
		f := float64(age-a.Age) / float64(b.Age-a.Age)
		return a.Usage + f*(b.Usage-a.Usage), true
	}
	return 0, false
}
