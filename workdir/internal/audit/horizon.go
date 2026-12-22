package audit

import (
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

const (
	// horizonShare is the share of the observed history a date may reach ahead.
	horizonShare = 0.5
	// maxHalfSpread is how many times faster one half of the history may rise
	// than the other before the trend counts as unsteady.
	maxHalfSpread = 2.0
)

// horizonTrend is trendRisk for the slow resources: disks, volumes and quotas.
// It gives no date further than half of the history, and a range from the pace
// of each half. A resource that may be full by then but rises unsteadily is
// listed without a date, with the reason.
func horizonTrend(base Risk, samples []failuremodes.Sample, floor time.Duration, now time.Time) (Risk, bool) {
	history := span(samples)
	growth, measured := failuremodes.GrowthOf(samples)
	if history < floor || !measured {
		return trendRisk(base, samples, max(floor, history+minStep), now)
	}
	base.History = Duration(history)
	reach := time.Duration(float64(history) * horizonShare)
	forecast, steady := failuremodes.ForecastToLimit(samples, minAgreement)
	if why := unsteady(growth, steady); why != "" {
		if !fullWithin(growth, reach) {
			return Risk{}, false
		}
		ready := now.Add(PassInterval)
		return undated(base, ready, "now at "+percent(growth.Ratio)+" of the limit, "+why+notSteady), true
	}
	if forecast.ETF > maxHorizon {
		return Risk{}, false
	}
	if forecast.ETF > reach {
		text := "rising, now at " + percent(forecast.Ratio) + " of the limit, too far to date: " + Human(history) + " of history allow a date up to " + Human(reach) + " ahead"
		return undated(base, now.Add(untilDated(forecast.ETF, history)), text), true
	}
	return dated(base, growth, forecast, reach, now), true
}

// unsteady tells why a trend carries no date, or "" when it does.
func unsteady(g failuremodes.Growth, steady bool) string {
	switch {
	case g.First <= 0:
		return "only the second half of the history rises"
	case g.Second <= 0:
		return "the second half of the history does not rise"
	case g.First > g.Second*maxHalfSpread || g.Second > g.First*maxHalfSpread:
		return "the two halves of the history rose at different rates"
	case !steady:
		return "the rise comes and goes"
	}
	return ""
}

// fullWithin reports whether an unsteady resource still rises, is used enough
// to watch, and would be full within reach at its fastest pace.
func fullWithin(g failuremodes.Growth, reach time.Duration) bool {
	_, near := g.TimeToLimit(max(g.Whole, g.Second), reach)
	return near && g.Second > 0 && g.Ratio >= watchRatio
}

// untilDated is the time before a steady trend gets a date: the history grows
// while the limit comes closer, until the history kept is at its longest.
func untilDated(left, history time.Duration) time.Duration {
	growing := time.Duration(float64(left-time.Duration(float64(history)*horizonShare)) / (1 + horizonShare))
	return max(growing, left-time.Duration(float64(lookbackMax)*horizonShare))
}

// undated is a risk without a date, looked at again at ready.
func undated(base Risk, ready time.Time, why string) Risk {
	out := base
	out.Calibration, out.ReadyAt = Calibrating, &ready
	out.Severity, out.Confidence = SeverityInfo, ConfidenceLow
	out.Evidence = withEvidence(base.Evidence, why)
	return out
}

// dated is a risk with its date and range. The end of the range is left out
// when it goes past reach, and the evidence says so.
func dated(base Risk, g failuremodes.Growth, f failuremodes.Forecast, reach time.Duration, now time.Time) Risk {
	early, late := paceRange(g, f)
	deadline, first := now.Add(f.ETF), now.Add(early)
	out := base
	out.Deadline, out.DeadlineMin = &deadline, &first
	between := "between " + Human(early) + " and more than " + Human(reach)
	if late <= reach {
		last := now.Add(late)
		out.DeadlineMax = &last
		between = "between " + Human(early) + " and " + Human(late)
	}
	out.Calibration = Ready
	out.Confidence, out.Severity = confidence(time.Duration(base.History), f.Agreement), severity(f.ETF)
	out.Evidence = withEvidence(base.Evidence, "now at "+percent(f.Ratio)+" of the limit, limit reached in about "+Human(f.ETF)+", "+between)
	return out
}

// paceRange is the earliest and latest time to the limit, from the spread of
// the whole trend and the pace of each half.
func paceRange(g failuremodes.Growth, f failuremodes.Forecast) (early, late time.Duration) {
	early, late = f.ETF, max(f.ETF, f.ETFLate)
	if f.ETFEarly > 0 {
		early = min(early, f.ETFEarly)
	}
	if f.ETFLate == 0 {
		// A quarter of the readings do not rise: the end is unknown.
		late = maxHorizon
	}
	for _, rate := range []float64{g.First, g.Second} {
		if left, ok := g.TimeToLimit(rate, maxHorizon*maxExtrapolation); ok {
			early, late = min(early, left), max(late, left)
		}
	}
	return early, late
}

// withEvidence is the evidence with one more value, in a new list.
func withEvidence(evidence []Evidence, value string) []Evidence {
	out := make([]Evidence, 0, len(evidence)+1)
	return append(append(out, evidence...), Evidence{Value: value})
}
