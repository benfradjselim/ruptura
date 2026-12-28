package failuremodes

import (
	"maps"
	"sort"
	"sync"
	"time"
)

// estimateMaxAge is how long an estimate stays valid without a new reading.
const estimateMaxAge = 3 * time.Minute

// forecastOverOOM is the farthest forecast that replaces a symptom of a recent
// OOM kill. The API lists a saturation forecast up to an hour away; beyond it
// the OOM stays the reported failure.
const forecastOverOOM = time.Hour

// maxRestartHistory bounds the restart times kept per pod.
const maxRestartHistory = 64

type podState struct {
	workload string
	detector *Saturation
	estimate Estimate
	valid    bool
	seen     time.Time
	// read is the time of the last memory reading. It stops when the container
	// is down, while seen goes on with the restart count.
	read time.Time

	condition    *Condition
	condEstimate Estimate
	condValid    bool
	condSeen     time.Time
	restarts     int
	counted      bool
	history      []time.Time

	eventSeen   time.Time
	eventReason string
	backOffSeen time.Time
	lastOOM     bool

	// retiring marks a pod that is terminating or belongs to a superseded
	// release: its forecasts describe a pod about to go away.
	retiring bool

	// ceiling and ceilingSource are the usual level of a pod with no memory
	// limit, zero for a pod with one.
	ceiling       float64
	ceilingSource string
	// capacity is the last capacity the saturation history was read against.
	capacity float64
}

// Tracker keeps one estimator per pod and answers per workload. It is safe for
// concurrent use.
type Tracker struct {
	mu              sync.RWMutex
	pods            map[string]*podState
	replicas        map[string]replicaState
	rollouts        map[string]time.Time
	failures        map[string][]time.Time
	forecasts       map[string]time.Time
	outcomes        []failureOutcome
	recorder        func(workload string, at time.Time)
	outcomeRecorder func(at time.Time, lead time.Duration)
	versions        map[string]string
	releases        map[string]*releaseState
	young           youngState
	// podStarts reads the state of a pod, nil when there is no source.
	podStarts func(pod string) PodStart
	// unowned is the last start failure of each pod of unknown workload.
	unowned map[string]time.Time
}

// NewTracker returns an empty tracker.
func NewTracker() *Tracker {
	return &Tracker{pods: make(map[string]*podState), replicas: make(map[string]replicaState), rollouts: make(map[string]time.Time), failures: make(map[string][]time.Time), forecasts: make(map[string]time.Time),
		versions: make(map[string]string), releases: make(map[string]*releaseState), young: newYoungState(), unowned: make(map[string]time.Time)}
}

func (s *podState) recordRestarts(at time.Time, restarts int) bool {
	grew := s.counted && restarts > s.restarts
	if grew {
		s.history = append(s.history, at)
		if len(s.history) > maxRestartHistory {
			s.history = s.history[len(s.history)-maxRestartHistory:]
		}
	}
	s.restarts, s.counted = restarts, true
	return grew
}

// recordFailure keeps failure times per workload, because pods are replaced.
func (t *Tracker) recordFailure(workload string, at time.Time) {
	history := append(t.failures[workload], at)
	if len(history) > maxRestartHistory {
		history = history[len(history)-maxRestartHistory:]
	}
	t.failures[workload] = history
	t.recordOutcome(workload, at)
	if t.recorder != nil {
		t.recorder(workload, at)
	}
}

// SetFailureRecorder sets a callback that receives each new failure.
func (t *Tracker) SetFailureRecorder(recorder func(workload string, at time.Time)) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.recorder = recorder
}

// RestoreFailures loads failure times saved by an earlier run, oldest first.
func (t *Tracker) RestoreFailures(workload string, times []time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.failures[workload] = append([]time.Time(nil), times...)
}

// ObserveRestarts records the restart count of a pod with no usage reading,
// which is the normal case for a pod in CrashLoopBackOff.
func (t *Tracker) ObserveRestarts(workload, pod string, at time.Time, restarts int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.podLocked(workload, pod)
	if state.recordRestarts(at, restarts) {
		t.recordFailure(workload, at)
	}
	state.seen = at
}

// Observe records one reading for a pod that belongs to workload.
func (t *Tracker) Observe(workload, pod string, at time.Time, usage, capacity float64, restarts int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.podLocked(workload, pod)
	t.useCeilingLocked(state, capacity, "")
	t.observeLocked(state, workload, pod, at, usage, capacity, capacity, restarts)
}

// ObserveUnlimited records one reading for a pod with no memory limit, against
// ceiling, the usual level of its workload described by source. A forecast to
// pass the ceiling is reported as ModeMemoryBeyondUsual, never as saturation,
// because nothing kills the pod there. Release and divergence forecasts, which
// need a limit, are skipped.
func (t *Tracker) ObserveUnlimited(workload, pod string, at time.Time, usage, ceiling float64, source string, restarts int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.podLocked(workload, pod)
	t.useCeilingLocked(state, ceiling, source)
	t.observeLocked(state, workload, pod, at, usage, ceiling, 0, restarts)
	if state.valid {
		state.estimate.Mode = ModeMemoryBeyondUsual
		state.estimate.Ceiling, state.estimate.CeilingSource = ceiling, source
	}
}

// useCeilingLocked rescales a pod's history when its capacity changes, so that
// a new ceiling, or a limit set on a pod that had none, keeps the trend intact.
func (t *Tracker) useCeilingLocked(state *podState, capacity float64, source string) {
	state.ceiling, state.ceilingSource = 0, ""
	if source != "" {
		state.ceiling, state.ceilingSource = capacity, source
	}
	if state.detector != nil && capacity > 0 && state.capacity > 0 && state.capacity != capacity {
		state.detector.rescale(state.capacity / capacity)
	}
}

func (t *Tracker) observeLocked(state *podState, workload, pod string, at time.Time, usage, capacity, releaseCapacity float64, restarts int) {
	if state.detector == nil {
		state.detector = NewSaturation()
	}
	if state.recordRestarts(at, restarts) {
		t.recordFailure(workload, at)
	}
	state.estimate, state.valid = state.detector.Observe(at, usage, capacity, restarts)
	state.estimate.Pod = pod
	state.seen, state.read = at, at
	if capacity > 0 {
		state.capacity = capacity
	}
	if version := t.versions[pod]; version != "" {
		release, ok := t.releases[workload]
		if !ok {
			release = newReleaseState()
			t.releases[workload] = release
		}
		release.observe(pod, version, at, usage, releaseCapacity)
	}
}

// ObserveVersion records the release a pod runs, such as its ReplicaSet. It is
// read by the next memory observation of the pod.
func (t *Tracker) ObserveVersion(pod, version string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.versions[pod] = version
}

// ObserveRetiring records whether a pod is terminating or belongs to a release
// its workload no longer runs. A retiring pod keeps feeding history, but its
// saturation, throttling, regression and divergence forecasts are not reported:
// a rollout or a rollback replaces it before they matter.
func (t *Tracker) ObserveRetiring(workload, pod string, retiring bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.podLocked(workload, pod).retiring = retiring
}

func (t *Tracker) podLocked(workload, pod string) *podState {
	state, ok := t.pods[pod]
	if !ok {
		state = &podState{workload: workload}
		t.pods[pod] = state
	}
	return state
}

// ObserveCondition records one throttling ratio for a pod that belongs to
// workload.
func (t *Tracker) ObserveCondition(workload, pod string, at time.Time, ratio float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.podLocked(workload, pod)
	if state.condition == nil {
		state.condition = NewCondition()
	}
	state.condEstimate, state.condValid = state.condition.Observe(at, ratio)
	state.condEstimate.Pod = pod
	state.condSeen = at
}

// Worst returns the most urgent fresh estimate across a workload's pods and
// modes, except memory beyond a usual level, which no failure follows (see
// Unusual). An imminent failure outranks a condition already in progress, which
// outranks a slower projection.
func (t *Tracker) Worst(workload string, now time.Time) (Estimate, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	var worst, forecast Estimate
	found, forecasting := false, false
	consider := func(est Estimate) {
		if !found || est.urgency() < worst.urgency() {
			worst, found = est, true
		}
		if !est.Mode.symptom() && est.ETF <= forecastOverOOM && (!forecasting || est.urgency() < forecast.urgency()) {
			forecast, forecasting = est, true
		}
	}
	oom, oomFound := Estimate{}, false
	regression, regressing := Estimate{}, false
	divergent, diverging := Estimate{}, false
	if release, ok := t.releases[workload]; ok {
		for pod, p := range release.pods {
			state, known := t.pods[pod]
			p.retiring = known && state.retiring
		}
		regression, regressing = release.estimate(now)
		divergent, diverging = release.divergence(now)
	}
	if regressing {
		consider(regression)
	} else if diverging {
		consider(divergent)
	}
	for pod, state := range t.pods {
		if state.workload != workload {
			continue
		}
		explained := (regressing && t.versions[pod] == regression.Version) || (!regressing && diverging && pod == divergent.Pod)
		if state.fresh(now) && state.estimate.Mode != ModeMemoryBeyondUsual && !(explained && state.estimate.Mode == ModeSaturation) {
			consider(state.estimate)
		}
		if state.condValid && now.Sub(state.condSeen) <= estimateMaxAge && !state.retiring {
			consider(state.condEstimate)
		}
		if est, ok := t.oomEstimateLocked(pod, state, now); ok {
			consider(est)
			if !oomFound {
				oom, oomFound = est, true
			}
		}
		if t.startBlockedLocked(pod, state, now) {
			consider(t.startupEstimate(workload, pod, state.eventReason, now))
		}
	}
	for pod, f := range t.young.estimates {
		if t.young.workload[pod] != workload || now.Sub(f.at) > estimateMaxAge {
			continue
		}
		if state, known := t.pods[pod]; known && state.retiring {
			continue
		}
		consider(f.estimate)
	}
	if est, ok := t.replicaEstimate(workload, now); ok {
		consider(est)
	}
	if est, ok := t.rolloutEstimate(workload, now); ok {
		consider(est)
	}
	if est, ok := t.recurrenceEstimate(workload, now); ok {
		if t.lastExitOOM(workload) {
			est.Reason = OOMReason
		}
		consider(est)
		// OOM kills in rhythm on a workload that leaks: the leak is the
		// cause, report one forecast that names it rather than the symptom.
		// A release regression or a diverging replica already names a cause.
		if saturation, leaking := t.saturationLocked(workload, now); leaking && est.Reason == OOMReason && !regressing && !diverging {
			// The joined date is the earlier of two candidates already
			// considered, so it can only tie the winner: replace the winner
			// only when it is one of those two, never another cause.
			joined := leakLoop(saturation, est)
			fromLoop := worst.Mode == ModeRecurrentFailure || worst.Mode == ModeSaturation
			if fromLoop && joined.urgency() <= worst.urgency() {
				worst = joined
			}
			if forecasting && joined.urgency() <= forecast.urgency() {
				forecast = joined
			}
		}
	}
	// A recent OOM kill is the cause of the restarts, missing replicas or
	// stalled rollout it brings: report the cause. A forecast of the next
	// failure still comes first, even when a symptom outranked it.
	if oomFound && found && worst.Mode.symptom() {
		if forecasting {
			return forecast, true
		}
		return oom, true
	}
	return worst, found
}

// saturationLocked returns the earliest fresh saturation forecast of a
// workload's live pods, the ones Worst considers. The caller holds the lock.
func (t *Tracker) saturationLocked(workload string, now time.Time) (Estimate, bool) {
	var best Estimate
	found := false
	for _, state := range t.pods {
		if state.workload != workload || !state.fresh(now) {
			continue
		}
		if state.estimate.Mode == ModeSaturation && (!found || state.estimate.ETF < best.ETF) {
			best, found = state.estimate, true
		}
	}
	return best, found
}

// symptom reports whether a mode describes a consequence that an OOM kill
// can cause, rather than a forecast or a cause of its own.
func (m Mode) symptom() bool {
	switch m {
	case ModeReplicasUnavailable, ModeStartupStuck, ModeRolloutStuck, ModeCPUThrottling, ModeOOMKilled:
		return true
	}
	return false
}

// startupEstimate names a pod start blocked by an event. A pod the scheduler
// cannot place leaves its workload short of replicas, which is the failure:
// it is reported at once as replicas_unavailable, with the missing count when
// known. Other causes, such as an image or a mount, are startup_stuck.
// The caller holds the lock.
func (t *Tracker) startupEstimate(workload, pod, reason string, now time.Time) Estimate {
	if reason != schedulingReason {
		return Estimate{Mode: ModeStartupStuck, Pod: pod, Confidence: 1, Reason: reason}
	}
	missing := 1
	if state, ok := t.replicas[workload]; ok && now.Sub(state.seen) <= estimateMaxAge && state.missing > 0 {
		missing = state.missing
	}
	return Estimate{Mode: ModeReplicasUnavailable, Pod: pod, Confidence: 1, Reason: reason, Usage: float64(missing)}
}

// RecentRestarts counts restarts observed for a workload inside the window.
// Counts that predate the first observation are history and are not included,
// nor are the restarts of a pod deleted since.
func (t *Tracker) RecentRestarts(workload string, now time.Time, window time.Duration) int {
	t.mu.RLock()
	defer t.mu.RUnlock()
	total := 0
	for pod, state := range t.pods {
		if state.workload != workload {
			continue
		}
		for _, at := range state.history {
			if now.Sub(at) <= window && !t.deletedSinceLocked(pod, at) {
				total++
			}
		}
	}
	return total
}

// Prune forgets pods that have not been seen since the cutoff.
func (t *Tracker) Prune(cutoff time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for pod, state := range t.pods {
		if state.seen.Before(cutoff) && state.condSeen.Before(cutoff) && state.eventSeen.Before(cutoff) && state.backOffSeen.Before(cutoff) {
			delete(t.pods, pod)
			delete(t.versions, pod)
		}
	}
	maps.DeleteFunc(t.unowned, func(_ string, seen time.Time) bool { return seen.Before(cutoff) })
	t.young.prune(cutoff)
	for workload, release := range t.releases {
		release.prune(cutoff)
		if len(release.pods) == 0 && len(release.profiles) == 0 {
			delete(t.releases, workload)
		}
	}
}

// Workloads returns every workload the tracker has a recent reading for,
// sorted, so a fleet view can list workloads that have no failure.
func (t *Tracker) Workloads(now time.Time) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	seen := map[string]bool{}
	for _, state := range t.pods {
		if state.workload == "" {
			continue
		}
		if now.Sub(state.seen) <= estimateMaxAge || now.Sub(state.condSeen) <= estimateMaxAge {
			seen[state.workload] = true
		}
	}
	for workload, state := range t.replicas {
		if now.Sub(state.seen) <= estimateMaxAge {
			seen[workload] = true
		}
	}
	for workload := range t.releases {
		seen[workload] = true
	}
	out := make([]string, 0, len(seen))
	for workload := range seen {
		out = append(out, workload)
	}
	sort.Strings(out)
	return out
}
