package failuremodes

import (
	"testing"
	"time"
)

// A repaired application is no longer failing at the first pass after
// Kubernetes deleted its broken pod, whatever that pod went through.
func TestRepairedApplicationIsNotFailing(t *testing.T) {
	const workload, broken = "n/Deployment/w", "n/w-0"
	start := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	broke := start.Add(4 * time.Minute)
	pass := broke.Add(30 * time.Second)
	readyPod := func(created time.Time) PodStart {
		return PodStart{State: PodPresent, Created: created, Scheduled: true, Containers: []ContainerStart{{Running: true, Ready: true, At: created}}}
	}
	tests := []struct {
		name        string
		pods        map[string]PodStart
		wantFailing bool
	}{
		{"broken pod still there", map[string]PodStart{broken: {State: PodPresent, Created: start}}, true},
		{"broken pod unreadable", map[string]PodStart{broken: {State: PodUnreadable}}, true},
		{"new pod ready, broken pod not deleted yet", map[string]PodStart{broken: {State: PodPresent, Created: start}, "n/w-1": readyPod(broke)}, true},
		{"new pod ready, broken pod deleted", map[string]PodStart{broken: {State: PodGone}, "n/w-1": readyPod(broke)}, false},
		{"pod recreated under the same name", map[string]PodStart{broken: readyPod(broke.Add(time.Second))}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			// Arrange
			tr := NewTracker()
			tr.SetPodStarts(func(pod string) PodStart { return tc.pods[pod] })
			for restarts := range CrashLoopRestarts + 1 {
				tr.ObserveRestarts(workload, broken, start.Add(time.Duration(restarts)*time.Minute), restarts)
			}
			tr.ObserveOOM(workload, broken, true, broke)
			tr.ObserveEvent(workload, broken, "BackOff", "Back-off restarting failed container app", broke)

			// Act
			backOff := tr.CrashBackOff(workload, pass)
			looping := tr.RecentRestarts(workload, pass, CrashLoopWindow) >= CrashLoopRestarts
			estimate, failing := tr.Worst(workload, pass)

			// Assert
			if backOff != tc.wantFailing || looping != tc.wantFailing || failing != tc.wantFailing {
				t.Errorf("back-off %v, crash loop %v, failure %v (%s); want %v", backOff, looping, failing, estimate.Mode, tc.wantFailing)
			}
		})
	}
}
