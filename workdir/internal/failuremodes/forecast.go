package failuremodes

import (
	"sort"
	"time"
)

// forecastMaxPoints bounds the pair slopes of a long series, which grow with
// the square of its length.
const forecastMaxPoints = 120

// Sample is one reading of a ratio to its limit at a time.
type Sample struct {
	At    time.Time
	Ratio float64
}

// Forecast is the time left before a series of ratios reaches 1, computed with
// the estimator of the live saturation mode.
type Forecast struct {
	ETF      time.Duration
	ETFEarly time.Duration
	ETFLate  time.Duration
	// Agreement is the share of changing pairs that rise.
	Agreement float64
	// Ratio is the last reading.
	Ratio float64
}

// ForecastToLimit applies the Theil-Sen trend, the sustained and decelerating
// guards and the slope band of the live estimator to a long series. It returns
// false when the series does not rise steadily towards its limit.
func ForecastToLimit(samples []Sample, minAgreement float64) (Forecast, bool) {
	points := downsample(samples, forecastMaxPoints)
	if len(points) < saturationMinSamples {
		return Forecast{}, false
	}
	slopes := pairSlopes(points)
	slope, agree := theilSen(slopes)
	if slope <= 0 || agree < minAgreement {
		return Forecast{}, false
	}
	if !sustained(points, slope) || decelerating(points, slope) {
		return Forecast{}, false
	}
	if !lowsRising(points, slope) || riseStopped(points) {
		return Forecast{}, false
	}
	last := points[len(points)-1].usage
	remaining := 1 - last
	if remaining < 0 {
		remaining = 0
	}
	low, high := slopeBand(slopes)
	early, late := failureBand(remaining, low, high)
	return Forecast{
		ETF:       time.Duration(remaining / slope * float64(time.Second)),
		ETFEarly:  early,
		ETFLate:   late,
		Agreement: agree,
		Ratio:     last,
	}, true
}

// downsample sorts samples by time and keeps at most max of them, evenly spaced
// by index, always keeping the first and the last.
func downsample(samples []Sample, max int) []point {
	sorted := append([]Sample(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].At.Before(sorted[j].At) })
	if len(sorted) <= max {
		out := make([]point, len(sorted))
		for i, s := range sorted {
			out[i] = point{s.At, s.Ratio}
		}
		return out
	}
	out := make([]point, 0, max)
	step := float64(len(sorted)-1) / float64(max-1)
	for i := 0; i < max; i++ {
		s := sorted[int(float64(i)*step+0.5)]
		out = append(out, point{s.At, s.Ratio})
	}
	return out
}

const (
	// lowsQuarters is how many slices of the window, by time, lowsRising compares.
	lowsQuarters = 4
	// minLowsRise is the share of the expected rise the low of each slice must
	// gain over the low of the slice before.
	minLowsRise = 0.25
	// stallFactor times the usual gap between record highs is how long a series
	// may go without a new high before its rise counts as stopped.
	stallFactor = 1.5
	// minStall keeps noise on a smooth rise, whose highs come every sample,
	// from reading as a stop.
	minStall = 15 * time.Minute
)

// lowsRising reports whether the low of each quarter of the window, by time,
// is above the low of the quarter before by at least minLowsRise of what the
// slope predicts. A leak lifts its troughs, even under a collector sawtooth;
// a sawtooth over a flat baseline, or a warm-up followed by one, keeps them
// level, while its ramps fool the slope.
func lowsRising(points []point, slope float64) bool {
	first, last := points[0].at, points[len(points)-1].at
	quarter := last.Sub(first) / lowsQuarters
	if quarter <= 0 {
		return false
	}
	lows := make([]float64, lowsQuarters)
	seen := make([]bool, lowsQuarters)
	for _, p := range points {
		i := int(p.at.Sub(first) / quarter)
		if i >= lowsQuarters {
			i = lowsQuarters - 1
		}
		if !seen[i] || p.usage < lows[i] {
			lows[i], seen[i] = p.usage, true
		}
	}
	need := slope * quarter.Seconds() * minLowsRise
	prev := -1
	for i := range lows {
		if !seen[i] {
			continue
		}
		if prev >= 0 && lows[i]-lows[prev] < need*float64(i-prev) {
			return false
		}
		prev = i
	}
	return true
}

// riseStopped reports whether the series has gone without a new high for longer
// than stallFactor times the median gap between its earlier highs, and longer
// than minStall. A quota or disk that rose in steps and then stopped keeps a
// positive slope over the window, so its deadline would recede pass after pass.
func riseStopped(points []point) bool {
	var highs []time.Time
	top := points[0].usage
	for _, p := range points[1:] {
		if p.usage > top {
			top = p.usage
			highs = append(highs, p.at)
		}
	}
	if len(highs) < 2 {
		return false
	}
	gaps := make([]time.Duration, len(highs)-1)
	for i := 1; i < len(highs); i++ {
		gaps[i-1] = highs[i].Sub(highs[i-1])
	}
	sort.Slice(gaps, func(i, j int) bool { return gaps[i] < gaps[j] })
	limit := time.Duration(float64(gaps[len(gaps)/2]) * stallFactor)
	if limit < minStall {
		limit = minStall
	}
	return points[len(points)-1].at.Sub(highs[len(highs)-1]) > limit
}
