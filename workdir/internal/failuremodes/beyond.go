package failuremodes

import "time"

// ModeMemoryBeyondUsual is a pod with no memory limit projected to grow past
// the usual level of its workload: a namespace default set by the operator, or
// the 7-day 99th percentile plus a margin. Nothing kills the pod there, so it
// is information, never a failure: Worst leaves it out and Unusual returns it.
const ModeMemoryBeyondUsual Mode = "memory_beyond_usual"

// Unusual returns the pod of a workload closest to passing its usual level, for
// pods with no memory limit. It names no failure and no deadline.
func (t *Tracker) Unusual(workload string, now time.Time) (Estimate, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	var closest Estimate
	found := false
	for _, state := range t.pods {
		if state.workload != workload || state.estimate.Mode != ModeMemoryBeyondUsual || !state.fresh(now) {
			continue
		}
		if !found || state.estimate.ETF < closest.ETF {
			closest, found = state.estimate, true
		}
	}
	return closest, found
}

// fresh reports whether the memory estimate of a pod can be reported: it is
// recent and the pod is not about to be replaced.
func (s *podState) fresh(now time.Time) bool {
	return s.valid && now.Sub(s.read) <= estimateMaxAge && !s.retiring
}
