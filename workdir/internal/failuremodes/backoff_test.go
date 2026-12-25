package failuremodes

import (
	"testing"
	"time"
)

func TestCrashBackOff(t *testing.T) {
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name, reason, message string
		now                   time.Time
		want                  bool
	}{
		{"back-off restarting", "BackOff", "Back-off restarting failed container app in pod w-1", at.Add(time.Minute), true},
		{"expired", "BackOff", "Back-off restarting failed container app in pod w-1", at.Add(11 * time.Minute), false},
		{"image pull back-off is not a crash loop", "BackOff", "Back-off pulling image \"x\"", at.Add(time.Minute), false},
		{"other warning", "Unhealthy", "Readiness probe failed", at.Add(time.Minute), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTracker()
			tr.ObserveEvent("n/Deployment/w", "n/w-1", tc.reason, tc.message, at)
			if got := tr.CrashBackOff("n/Deployment/w", tc.now); got != tc.want {
				t.Errorf("CrashBackOff = %v, want %v", got, tc.want)
			}
			if tr.CrashBackOff("n/Deployment/other", tc.now) {
				t.Error("another workload must not be in back-off")
			}
		})
	}
}

// A back-off event stops counting once every container of the pod is ready
// again and none restarted three times in the last 30 minutes.
func TestCrashBackOff_FollowsThePod(t *testing.T) {
	at := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	now := at.Add(time.Minute)
	young, old := at.Add(-5*time.Minute), at.Add(-24*time.Hour)
	ready := func(restarts int) ContainerStart {
		return ContainerStart{Running: true, Ready: true, Restarts: restarts}
	}
	down := ContainerStart{Restarts: 1}
	recent := []time.Time{at.Add(-9 * time.Minute), at.Add(-4 * time.Minute), at}
	tests := []struct {
		name     string
		pod      PodStart
		failures []time.Time
		want     bool
	}{
		{"node restarted, pod ready", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{ready(2)}}, nil, false},
		{"node restarted, old pod with many old restarts", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{ready(40)}}, []time.Time{at.Add(-3 * time.Hour), at.Add(-2 * time.Hour), at}, false},
		{"still in back-off", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{down}}, nil, true},
		{"running, not ready", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{{Running: true, Restarts: 1}}}, nil, true},
		{"one container of two in back-off", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{ready(0), down}}, nil, true},
		{"init container in back-off", PodStart{State: PodPresent, Created: old, Init: []ContainerStart{down}, Containers: []ContainerStart{ready(0)}}, nil, true},
		{"no container status yet", PodStart{State: PodPresent, Created: old}, nil, true},
		{"young pod, ready after three restarts", PodStart{State: PodPresent, Created: young, Containers: []ContainerStart{ready(3)}}, nil, true},
		{"young pod, one restart in each of three containers", PodStart{State: PodPresent, Created: young, Containers: []ContainerStart{ready(1), ready(1), ready(1)}}, nil, false},
		{"old pod, ready after three recent restarts", PodStart{State: PodPresent, Created: old, Containers: []ContainerStart{ready(40)}}, recent, true},
		{"pod not readable", PodStart{State: PodUnreadable}, nil, true},
		{"pod deleted", PodStart{State: PodGone}, nil, false},
		{"pod recreated under the same name", PodStart{State: PodPresent, Created: at.Add(30 * time.Second)}, nil, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTracker()
			tr.SetPodStarts(func(string) PodStart { return tc.pod })
			tr.RestoreFailures("n/Deployment/w", tc.failures)
			tr.ObserveEvent("n/Deployment/w", "n/w-1", "BackOff", "Back-off restarting failed container app", at)
			if got := tr.CrashBackOff("n/Deployment/w", now); got != tc.want {
				t.Errorf("CrashBackOff = %v, want %v", got, tc.want)
			}
		})
	}
}

// A crash loop is reported without a gap from its third restart on, although
// its container is ready for a few seconds after each one.
func TestCrashBackOff_LoopDoesNotFlicker(t *testing.T) {
	created := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	const run = 5 * time.Second
	var container ContainerStart
	tr := NewTracker()
	tr.SetPodStarts(func(string) PodStart {
		return PodStart{State: PodPresent, Created: created, Containers: []ContainerStart{container}}
	})
	check := func(now time.Time) {
		t.Helper()
		if container.Restarts >= CrashLoopRestarts && !tr.CrashBackOff("w", now) && tr.RecentRestarts("w", now, CrashLoopWindow) < CrashLoopRestarts {
			t.Fatalf("not reported %s after the start, restart %d, ready %v", now.Sub(created), container.Restarts, container.Ready)
		}
	}
	now, delay := created, 10*time.Second
	for restart := range 20 {
		container = ContainerStart{Running: true, Ready: true, Restarts: restart}
		tr.ObserveRestarts("w", "n/p", now, restart)
		check(now)
		now = now.Add(run)
		container = ContainerStart{Restarts: restart}
		tr.ObserveEvent("w", "n/p", "BackOff", "Back-off restarting failed container app", now)
		check(now)
		now = now.Add(delay)
		check(now)
		delay = min(2*delay, 5*time.Minute)
	}
}

func TestCrashBackOffDoesNotMakeStartupStuck(t *testing.T) {
	at := time.Date(2026, 11, 6, 10, 0, 0, 0, time.UTC)
	tr := NewTracker()
	tr.ObserveEvent("n/Deployment/w", "n/w-1", "BackOff", "Back-off restarting failed container app", at)
	if est, ok := tr.Worst("n/Deployment/w", at.Add(time.Minute)); ok && est.Mode == ModeStartupStuck {
		t.Errorf("a crash back-off is not a startup failure: %+v", est)
	}
}

func TestRecurrentFailureCarriesOOMCause(t *testing.T) {
	start := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		oom  bool
		want string
	}{
		{"OOM kills", true, OOMReason},
		{"other exits", false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr := NewTracker()
			for i := 0; i <= 7; i++ {
				tr.ObserveRestarts("w", "n/p", start.Add(time.Duration(i)*11*time.Minute), i)
			}
			tr.ObserveOOM("w", "n/p", tc.oom, start.Add(77*time.Minute))
			est, ok := tr.Worst("w", start.Add(83*time.Minute))
			if !ok || est.Mode != ModeRecurrentFailure || est.Reason != tc.want {
				t.Errorf("estimate %+v, %v; want recurrent with reason %q", est, ok, tc.want)
			}
		})
	}
}
