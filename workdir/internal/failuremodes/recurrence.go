package failuremodes

import (
	"sort"
	"time"
)

// ModeRecurrentFailure is a failure expected from the rhythm of earlier failures.
const ModeRecurrentFailure Mode = "recurrent_failure"

const (
	// recurrenceMinFailures gives 5 intervals to judge regularity. With 3 intervals,
	// 8 percent of random failure times looked like a rhythm.
	recurrenceMinFailures = 6
	// recurrenceMaxSpread is the highest spread of intervals, relative to their
	// median, that still counts as a rhythm.
	recurrenceMaxSpread = 0.2
	// recurrenceMinRegular is the share of intervals that must lie within
	// recurrenceNear of the median. A crash loop that comes in bursts has a
	// median of a few minutes that says nothing about the next burst: only half
	// of its intervals are near it.
	recurrenceMinRegular = 0.75
	recurrenceNear       = 0.5
	// recurrenceOverdue is how far past due a failure can be, in intervals,
	// before the rhythm counts as broken.
	recurrenceOverdue = 1.5
)

func medianDuration(values []time.Duration) time.Duration {
	sorted := append([]time.Duration(nil), values...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	middle := len(sorted) / 2
	if len(sorted)%2 == 1 {
		return sorted[middle]
	}
	return (sorted[middle-1] + sorted[middle]) / 2
}

// nextFailure predicts the next failure from past failure times, sorted oldest
// first. It returns the time left, the interval of the rhythm, its regularity,
// and whether a rhythm exists. An overdue failure within tolerance has zero
// time left.
func nextFailure(times []time.Time, now time.Time) (time.Duration, time.Duration, float64, bool) {
	if len(times) < recurrenceMinFailures {
		return 0, 0, 0, false
	}
	intervals := make([]time.Duration, 0, len(times)-1)
	for i := 1; i < len(times); i++ {
		intervals = append(intervals, times[i].Sub(times[i-1]))
	}
	interval := medianDuration(intervals)
	if interval <= 0 {
		return 0, 0, 0, false
	}
	regular := 0
	deviations := make([]time.Duration, 0, len(intervals))
	for _, value := range intervals {
		deviation := value - interval
		if deviation < 0 {
			deviation = -deviation
		}
		deviations = append(deviations, deviation)
		if float64(deviation) <= recurrenceNear*float64(interval) {
			regular++
		}
	}
	spread := float64(medianDuration(deviations)) / float64(interval)
	if spread >= recurrenceMaxSpread || float64(regular) < recurrenceMinRegular*float64(len(intervals)) {
		return 0, 0, 0, false
	}
	elapsed := now.Sub(times[len(times)-1])
	if float64(elapsed) > recurrenceOverdue*float64(interval) {
		return 0, 0, 0, false
	}
	remaining := interval - elapsed
	if remaining < 0 {
		remaining = 0
	}
	return remaining, interval, 1 - spread, true
}

// recurrenceEstimate reads the failure times of a workload.
func (t *Tracker) recurrenceEstimate(workload string, now time.Time) (Estimate, bool) {
	times := t.failures[workload]
	remaining, interval, confidence, ok := nextFailure(times, now)
	if !ok || !recurrenceWarns(remaining, interval) {
		return Estimate{}, false
	}
	return Estimate{Mode: ModeRecurrentFailure, ETF: remaining, Confidence: confidence, Interval: interval, Failures: len(times)}, true
}

// recurrenceWarns keeps a rhythm forecast to the second half of the interval
// and drops it once due. Warning right after a failure says only that the
// workload fails regularly, and an overdue rhythm either failed unseen yet or
// broke, so neither names a coming failure.
func recurrenceWarns(remaining, interval time.Duration) bool {
	return remaining > 0 && remaining <= interval/2
}
