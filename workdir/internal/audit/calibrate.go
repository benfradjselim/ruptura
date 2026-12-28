package audit

import (
	"slices"
	"strconv"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

const (
	// maxExtrapolation is how many times the observed history a deadline may
	// reach: a linear trend is not trusted far beyond the window it was fit on.
	maxExtrapolation = 3
	// maxHorizon drops deadlines too far away to be worth reporting.
	maxHorizon = 90 * 24 * time.Hour
	// minAgreement is the share of rising pairs a trend needs; under
	// strongAgreement the confidence drops one step.
	minAgreement    = 0.6
	strongAgreement = 0.8
	// watchRatio is the share of its limit a target must use, and still rise,
	// to be listed while it calibrates.
	watchRatio = 0.5

	criticalWithin = 24 * time.Hour
	warningWithin  = 7 * 24 * time.Hour
)

// Calibration floors per rule: the history a target needs before a deadline
// is shown. See docs/design in the internal notes for the reasons.
const (
	FloorContainerTrend = 2 * time.Hour
	FloorNodeTrend      = 6 * time.Hour
	FloorDiskTrend      = 6 * time.Hour
	FloorQuotaTrend     = 6 * time.Hour
	FloorPeak           = 24 * time.Hour
)

// confidence grades a deadline by the history behind it and the agreement of
// its trend.
func confidence(history time.Duration, agreement float64) string {
	level := 0
	switch {
	case history >= 7*24*time.Hour:
		level = 2
	case history >= 24*time.Hour:
		level = 1
	}
	if agreement > 0 && agreement < strongAgreement && level > 0 {
		level--
	}
	return [...]string{ConfidenceLow, ConfidenceMedium, ConfidenceHigh}[level]
}

// severity grades a risk by the time left before it hits.
func severity(left time.Duration) string {
	switch {
	case left <= criticalWithin:
		return SeverityCritical
	case left <= warningWithin:
		return SeverityWarning
	default:
		return SeverityInfo
	}
}

// maxSampleGap is the longest time between two samples that still counts as
// history: twice the widest step of a range query. A longer one is a hole.
const maxSampleGap = 2 * lookbackMax / rangePoints

// span is the time the samples cover, without the holes between them.
func span(samples []failuremodes.Sample) time.Duration {
	ordered := slices.Clone(samples)
	sortSamples(ordered)
	var covered time.Duration
	for i := 1; i < len(ordered); i++ {
		if gap := ordered[i].At.Sub(ordered[i-1].At); gap <= maxSampleGap {
			covered += gap
		}
	}
	return covered
}

// trendRisk turns a series of ratios into a deadline risk, or a calibrating
// one when the history is too short, or nothing when there is no rising trend.
// base carries the identity, summary, evidence and action of the risk.
func trendRisk(base Risk, samples []failuremodes.Sample, floor time.Duration, now time.Time) (Risk, bool) {
	history := span(samples)
	base.History = Duration(history)
	if history < floor {
		first, last, ok := ends(samples)
		if !ok || last <= first || last < watchRatio {
			return Risk{}, false
		}
		ready := now.Add(floor - history)
		base.Calibration, base.ReadyAt = Calibrating, &ready
		base.Severity, base.Confidence = SeverityInfo, ConfidenceLow
		base.Evidence = append(base.Evidence, Evidence{Value: "rising, now at " + percent(last) + " of the limit, " + Human(history) + " of history"})
		return base, true
	}
	forecast, ok := failuremodes.ForecastToLimit(samples, minAgreement)
	if !ok || forecast.ETF > maxHorizon {
		return Risk{}, false
	}
	if forecast.ETF > maxExtrapolation*history {
		wait := (forecast.ETF - maxExtrapolation*history) / (maxExtrapolation + 1)
		ready := now.Add(wait)
		base.Calibration, base.ReadyAt = Calibrating, &ready
		base.Severity, base.Confidence = SeverityInfo, ConfidenceLow
		base.Evidence = append(base.Evidence, Evidence{Value: "rising, now at " + percent(forecast.Ratio) + " of the limit"})
		return base, true
	}
	deadline := now.Add(forecast.ETF)
	base.Deadline = &deadline
	if forecast.ETFEarly > 0 {
		early := now.Add(forecast.ETFEarly)
		base.DeadlineMin = &early
	}
	if forecast.ETFLate > 0 {
		late := now.Add(forecast.ETFLate)
		base.DeadlineMax = &late
	}
	base.Calibration = Ready
	base.Confidence = confidence(history, forecast.Agreement)
	base.Severity = severity(forecast.ETF)
	base.Evidence = append(base.Evidence, Evidence{Value: "now at " + percent(forecast.Ratio) + " of the limit, limit reached in about " + Human(forecast.ETF)})
	return base, true
}

// ends returns the oldest and newest ratio of a series.
func ends(samples []failuremodes.Sample) (first, last float64, ok bool) {
	if len(samples) < 2 {
		return 0, 0, false
	}
	oldest, newest := samples[0], samples[0]
	for _, s := range samples[1:] {
		if s.At.Before(oldest.At) {
			oldest = s
		}
		if s.At.After(newest.At) {
			newest = s
		}
	}
	return oldest.Ratio, newest.Ratio, true
}

func percent(ratio float64) string {
	return strconv.Itoa(int(ratio*100+0.5)) + " %"
}
