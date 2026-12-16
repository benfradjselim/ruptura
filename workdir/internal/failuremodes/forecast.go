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
