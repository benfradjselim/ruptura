package failuremodes

import (
	"slices"
	"time"
)

// PodState says whether the status of a pod is known.
type PodState int

const (
	// PodUnreadable is a pod whose status could not be read.
	PodUnreadable PodState = iota
	// PodGone is a pod deleted or being deleted.
	PodGone
	// PodPresent is a pod whose status is known.
	PodPresent
)

// ContainerStart is whether a container runs, when it last started, zero when
// it never did, whether it is ready and how often it restarted.
type ContainerStart struct {
	Running  bool
	At       time.Time
	Ready    bool
	Restarts int
}

func (c ContainerStart) startedSince(at time.Time) bool {
	return c.Running || (!c.At.IsZero() && !c.At.Before(at))
}

// PodStart is how far a pod got in its start.
type PodStart struct {
	State      PodState
	Created    time.Time
	Scheduled  bool
	Init       []ContainerStart
	Containers []ContainerStart
}

// overcame reports whether the pod went past the start failure an event
// reported at a given time. One started container proves the node, the network
// and the volumes; only all of them prove every image.
func (p PodStart) overcame(reason string, at time.Time) bool {
	since := func(c ContainerStart) bool { return c.startedSince(at) }
	switch reason {
	case schedulingReason:
		return p.Scheduled
	case "FailedMount", "FailedAttachVolume", "FailedCreatePodSandBox":
		return slices.ContainsFunc(p.Init, since) || slices.ContainsFunc(p.Containers, since)
	}
	waiting := func(c ContainerStart) bool { return !since(c) }
	return len(p.Containers) > 0 && !slices.ContainsFunc(p.Containers, waiting)
}

// ready reports whether every container of the pod is ready. Kubernetes calls an
// init container ready once it completed.
func (p PodStart) ready() bool {
	waiting := func(c ContainerStart) bool { return !c.Ready }
	return p.State == PodPresent && len(p.Containers) > 0 && !slices.ContainsFunc(p.Init, waiting) && !slices.ContainsFunc(p.Containers, waiting)
}

// restartedOften reports whether a container of the pod restarted as often as in
// a crash loop, at any time.
func (p PodStart) restartedOften() bool {
	often := func(c ContainerStart) bool { return c.Restarts >= CrashLoopRestarts }
	return slices.ContainsFunc(p.Init, often) || slices.ContainsFunc(p.Containers, often)
}

// SetPodStarts sets the source of pod states, keyed namespace/pod. Without one,
// a start failure or back-off event counts until it is too old.
func (t *Tracker) SetPodStarts(source func(pod string) PodStart) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.podStarts = source
}

// deletedSinceLocked reports whether Kubernetes confirmed that the pod that
// failed at a given time is deleted: it is gone, or another one was created
// under its name. A pod that cannot be read is not known to be deleted.
func (t *Tracker) deletedSinceLocked(pod string, failed time.Time) bool {
	if t.podStarts == nil {
		return false
	}
	start := t.podStarts(pod)
	return start.State == PodGone || (start.State == PodPresent && start.Created.After(failed))
}

// startBlockedLocked reports whether the last start failure of a pod still
// blocks it.
func (t *Tracker) startBlockedLocked(pod string, state *podState, now time.Time) bool {
	if state.eventSeen.IsZero() || now.Sub(state.eventSeen) > startupEventMaxAge {
		return false
	}
	if t.podStarts == nil {
		return true
	}
	start := t.podStarts(pod)
	return start.State == PodPresent && !start.overcame(state.eventReason, state.eventSeen)
}

// ObserveUnownedEvent records a warning event of a pod whose workload is not
// known, which is never a failure: see UnverifiedStarts.
func (t *Tracker) ObserveUnownedEvent(pod, reason, message string, at time.Time) {
	if _, ok := startupFailure(reason, message); !ok {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if at.After(t.unowned[pod]) {
		t.unowned[pod] = at
	}
}

// UnverifiedStarts returns the pods with a recent start failure event whose
// state cannot be read, sorted: nobody can say whether they are still blocked.
func (t *Tracker) UnverifiedStarts(now time.Time) []string {
	t.mu.RLock()
	defer t.mu.RUnlock()
	if t.podStarts == nil {
		return nil
	}
	var pods []string
	add := func(pod string, seen time.Time) {
		if !seen.IsZero() && now.Sub(seen) <= startupEventMaxAge && t.podStarts(pod).State == PodUnreadable {
			pods = append(pods, pod)
		}
	}
	for pod, state := range t.pods {
		add(pod, state.eventSeen)
	}
	for pod, seen := range t.unowned {
		add(pod, seen)
	}
	slices.Sort(pods)
	return slices.Compact(pods)
}
