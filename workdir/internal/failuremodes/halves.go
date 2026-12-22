package failuremodes

import (
	"sort"
	"time"
)

// Growth is how fast a series of ratios rises, per second, over its whole
// window and over each half of it by time.
type Growth struct {
	Whole, First, Second float64
	// Ratio is the last reading.
	Ratio float64
}

// GrowthOf measures the growth of a series with the median of pairwise slopes.
// It returns false when one half has too few samples to measure.
func GrowthOf(samples []Sample) (Growth, bool) {
	points := downsample(samples, forecastMaxPoints)
	if len(points) < 2*saturationMinSamples {
		return Growth{}, false
	}
	middle := points[0].at.Add(points[len(points)-1].at.Sub(points[0].at) / 2)
	split := sort.Search(len(points), func(i int) bool { return points[i].at.After(middle) })
	if split < saturationMinSamples || len(points)-split < saturationMinSamples {
		return Growth{}, false
	}
	slope := func(part []point) float64 {
		median, _ := theilSen(pairSlopes(part))
		return median
	}
	return Growth{Whole: slope(points), First: slope(points[:split]), Second: slope(points[split:]), Ratio: points[len(points)-1].usage}, true
}

// TimeToLimit is the time a series takes from its last reading to 1 at a rate
// per second. It returns false when the rate does not lead there within max.
func (g Growth) TimeToLimit(rate float64, max time.Duration) (time.Duration, bool) {
	left := 1 - g.Ratio
	if left < 0 {
		left = 0
	}
	if rate <= 0 || left/rate > max.Seconds() {
		return 0, false
	}
	return time.Duration(left / rate * float64(time.Second)), true
}
