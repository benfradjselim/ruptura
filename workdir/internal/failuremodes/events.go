package failuremodes

import (
	"strings"
	"time"
)

// ModeStartupStuck is a pod that cannot start. It is detected, not predicted.
const ModeStartupStuck Mode = "startup_stuck"

// startupEventMaxAge is how long a startup failure event stays valid. Kubernetes
// repeats these events every few minutes, up to its 5 minute back-off.
const startupEventMaxAge = 10 * time.Minute

// startupStuckUrgency ranks a pod that cannot start as already failing.
const startupStuckUrgency = time.Minute

var startupFailureReasons = map[string]bool{
	"FailedMount":            true,
	"FailedAttachVolume":     true,
	"FailedScheduling":       true,
	"FailedCreatePodSandBox": true,
	"InvalidImageName":       true,
	"FailedCreate":           true,
}

// schedulingReason is the event of a pod the scheduler cannot place.
const schedulingReason = "FailedScheduling"

// imagePullReason names image failures, which Kubernetes reports with the generic
// reason Failed and details in the message.
const imagePullReason = "ImagePull"

// startupFailure returns the cause of an event that blocks a start.
func startupFailure(reason, message string) (string, bool) {
	if startupFailureReasons[reason] {
		return reason, true
	}
	failedPull := reason == "Failed" && (strings.Contains(message, "ErrImagePull") || strings.Contains(message, "ImagePullBackOff"))
	waitingPull := reason == "BackOff" && strings.Contains(message, "pulling image")
	if failedPull || waitingPull {
		return imagePullReason, true
	}
	return "", false
}

// crashBackOffMaxAge is how long a crash back-off event keeps a workload in a
// crash loop. Kubernetes repeats it at each back-off, up to every 5 minutes.
const crashBackOffMaxAge = 10 * time.Minute

// CrashLoopRestarts restarts within CrashLoopWindow are a crash loop, even while
// the container is ready between two crashes. Kubernetes back-off limits a
// looping pod to about one restart every five minutes.
const (
	CrashLoopRestarts = 3
	CrashLoopWindow   = 30 * time.Minute
)

// crashBackOff reports the event Kubernetes sends when it delays restarting a
// container that keeps failing, the CrashLoopBackOff state.
func crashBackOff(reason, message string) bool {
	return reason == "BackOff" && strings.Contains(message, "restarting failed container")
}

// ObserveEvent records a Kubernetes warning event for a pod of workload.
// Reasons that neither block a start nor signal a crash back-off are ignored.
func (t *Tracker) ObserveEvent(workload, pod, reason, message string, at time.Time) {
	if crashBackOff(reason, message) {
		t.mu.Lock()
		defer t.mu.Unlock()
		state := t.podLocked(workload, pod)
		if at.After(state.backOffSeen) {
			state.backOffSeen = at
		}
		return
	}
	cause, ok := startupFailure(reason, message)
	if !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	state := t.podLocked(workload, pod)
	if at.After(state.eventSeen) {
		state.eventSeen = at
		state.eventReason = cause
	}
}

// CrashBackOff reports whether a pod of workload is in a crash back-off now.
func (t *Tracker) CrashBackOff(workload string, now time.Time) bool {
	t.mu.RLock()
	defer t.mu.RUnlock()
	for pod, state := range t.pods {
		if state.workload == workload && t.backOffLocked(pod, state, now) {
			return true
		}
	}
	return false
}

// backOffLocked reports whether the last back-off event of a pod still counts.
// It stops once the pod is ready again, as after a restart of its node, unless
// the pod is in a crash loop, or once the pod is deleted. A pod that cannot be
// read keeps its event.
func (t *Tracker) backOffLocked(pod string, state *podState, now time.Time) bool {
	if state.backOffSeen.IsZero() || now.Sub(state.backOffSeen) > crashBackOffMaxAge {
		return false
	}
	if t.podStarts == nil {
		return true
	}
	if t.deletedSinceLocked(pod, state.backOffSeen) {
		return false
	}
	start := t.podStarts(pod)
	return !start.ready() || t.crashLoopingLocked(start, state.workload, now)
}

// crashLoopingLocked reports whether a pod restarted often in the last
// CrashLoopWindow. Kubernetes gives the restarts since the pod was created: for
// an older pod, the failures recorded for its workload, which outlive a restart
// of the engine, say whether they are recent.
func (t *Tracker) crashLoopingLocked(start PodStart, workload string, now time.Time) bool {
	if !start.restartedOften() {
		return false
	}
	if now.Sub(start.Created) <= CrashLoopWindow {
		return true
	}
	recent := 0
	for _, at := range t.failures[workload] {
		if now.Sub(at) <= CrashLoopWindow {
			recent++
		}
	}
	return recent >= CrashLoopRestarts
}
