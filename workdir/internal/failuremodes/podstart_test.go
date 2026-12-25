package failuremodes

import (
	"math/rand"
	"slices"
	"testing"
	"time"
)

var startAt = time.Date(2026, 12, 22, 21, 57, 0, 0, time.UTC)

func running(at time.Time) ContainerStart { return ContainerStart{Running: true, At: at} }

// 225: a failed-start event counts only while the pod is still blocked by it.
func TestTracker_StartupEventFollowsThePod(t *testing.T) {
	before, after := startAt.Add(-time.Minute), startAt.Add(20*time.Second)
	blocked := []ContainerStart{{}}
	cases := []struct {
		name, reason, message string
		pod                   PodStart
		want                  bool
	}{
		{"not scheduled yet", "FailedScheduling", "", PodStart{State: PodPresent}, true},
		{"scheduled since", "FailedScheduling", "", PodStart{State: PodPresent, Scheduled: true, Containers: blocked}, false},
		{"volume still missing", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true, Containers: blocked}, true},
		{"no container status yet", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true}, true},
		{"running since", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true, Containers: []ContainerStart{running(after)}}, false},
		{"started then stopped since", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true, Containers: []ContainerStart{{At: after}}}, false},
		{"started before, blocked now", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true, Containers: []ContainerStart{{At: before}}}, true},
		{"init container runs, so volumes are mounted", "FailedMount", "", PodStart{State: PodPresent, Scheduled: true, Init: []ContainerStart{running(after)}, Containers: blocked}, false},
		{"image still missing", "Failed", "Error: ErrImagePull", PodStart{State: PodPresent, Scheduled: true, Containers: blocked}, true},
		{"one image of two still missing", "Failed", "Error: ErrImagePull", PodStart{State: PodPresent, Scheduled: true, Containers: []ContainerStart{running(after), {}}}, true},
		{"init image pulled, main image missing", "Failed", "Error: ErrImagePull", PodStart{State: PodPresent, Scheduled: true, Init: []ContainerStart{running(after)}, Containers: blocked}, true},
		{"image pulled since", "Failed", "Error: ErrImagePull", PodStart{State: PodPresent, Scheduled: true, Containers: []ContainerStart{running(after)}}, false},
		{"pod deleted", "FailedScheduling", "", PodStart{State: PodGone}, false},
		{"pod not readable", "FailedMount", "", PodStart{State: PodUnreadable}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			tr := NewTracker()
			tr.SetPodStarts(func(string) PodStart { return c.pod })
			tr.ObserveEvent("w", "n/p", c.reason, c.message, startAt)
			if _, ok := tr.Worst("w", startAt.Add(time.Minute)); ok != c.want {
				t.Errorf("failure = %v, want %v", ok, c.want)
			}
		})
	}
}

func TestTracker_UnverifiedStarts(t *testing.T) {
	states := map[string]PodStart{"n/blocked": {State: PodPresent}, "n/gone": {State: PodGone}}
	tr := NewTracker()
	tr.SetPodStarts(func(pod string) PodStart { return states[pod] })
	for _, pod := range []string{"n/unread", "n/blocked", "n/gone"} {
		tr.ObserveEvent("w", pod, "FailedMount", "", startAt)
	}
	tr.ObserveUnownedEvent("n/orphan", "FailedMount", "", startAt)
	tr.ObserveUnownedEvent("n/crash", "BackOff", "Back-off restarting failed container", startAt)
	if got, want := tr.UnverifiedStarts(startAt.Add(time.Minute)), []string{"n/orphan", "n/unread"}; !slices.Equal(got, want) {
		t.Errorf("unverified = %v, want %v", got, want)
	}
	if got := tr.UnverifiedStarts(startAt.Add(startupEventMaxAge + time.Second)); len(got) != 0 {
		t.Errorf("old events still unverified: %v", got)
	}
	tr.Prune(startAt.Add(time.Hour))
	if len(tr.unowned) != 0 {
		t.Error("old events were kept")
	}
	if got := NewTracker().UnverifiedStarts(startAt); len(got) != 0 {
		t.Errorf("a new tracker reports %v", got)
	}
}

// Reading the pod state only removes start-up failures and the failures of a
// deleted pod: on the same readings, every failure reported with it is also
// reported without it.
func TestTracker_PodStateOnlyRemovesFailures(t *testing.T) {
	rng := rand.New(rand.NewSource(225))
	reasons := []string{"FailedScheduling", "FailedMount", "FailedAttachVolume", "InvalidImageName", "FailedCreatePodSandBox"}
	removed := 0
	for range 2000 {
		pod := PodStart{State: PodState(rng.Intn(3)), Scheduled: rng.Intn(2) == 0}
		for range rng.Intn(3) {
			pod.Containers = append(pod.Containers, ContainerStart{Running: rng.Intn(2) == 0, At: startAt.Add(time.Duration(rng.Intn(120)-60) * time.Second)})
		}
		plain, aware := NewTracker(), NewTracker()
		aware.SetPodStarts(func(string) PodStart { return pod })
		reason, throttled, crashed := reasons[rng.Intn(len(reasons))], rng.Intn(2) == 0, rng.Intn(2) == 0
		for _, tr := range []*Tracker{plain, aware} {
			tr.ObserveEvent("w", "n/p", reason, "", startAt)
			if throttled {
				tr.ObserveOOM("w", "n/p", true, startAt)
			}
			if crashed {
				tr.ObserveRestarts("w", "n/p", startAt, 0)
				tr.ObserveRestarts("w", "n/p", startAt.Add(time.Second), 1)
			}
		}
		now := startAt.Add(time.Minute)
		was, wasFailing := plain.Worst("w", now)
		is, isFailing := aware.Worst("w", now)
		if isFailing && !wasFailing {
			t.Fatalf("a failure was added: %+v", is)
		}
		if isFailing && is.Reason == reason && is != was {
			t.Fatalf("a start-up failure changed: %+v, was %+v", is, was)
		}
		if isFailing && pod.State == PodGone {
			t.Fatalf("a deleted pod still counts: %+v", is)
		}
		if wasFailing && !isFailing {
			removed++
			if was.Reason != reason && pod.State != PodGone {
				t.Fatalf("a failure that is not a failed start was removed: %+v", was)
			}
		}
	}
	if removed == 0 {
		t.Fatal("nothing was removed: the test proves nothing")
	}
}
