package failuremodes

import (
	"math/rand"
	"testing"
	"time"
)

// The lab's inputs, as the OOM loop pilot of 2026-12-03 showed them: cAdvisor
// scrapes every 62 s; the engine reads the summed series every 30 s and the
// OOM reason every 60 s; cAdvisor reads a container 0 when it is created,
// and a restarted one 0 for its first minute; the dead container's last
// scrape stays in the sum, next to its successor's, until a scrape after the
// restart marks it stale; the reading is stamped with its oldest scrape; the
// kubelet waits 10 s, then 20 s, 40 s and 80 s before each restart.
const (
	labScrape     = 62 * time.Second
	labPoll       = 30 * time.Second
	labOOMPoll    = 60 * time.Second
	labZeroSpan   = 70 * time.Second
	labReasonLag  = 30 * time.Second
	labNoiseShare = 0.02
)

var labBackoff = []time.Duration{10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second}

type labContainer struct{ start, kill time.Time }

type labScrapeSample struct {
	at    time.Time
	usage float64
}

// simulateLabLoop drives a tracker as the engine does on the lab, through
// kills OOM kills of a workload following curve, and returns the tracker.
func simulateLabLoop(t *testing.T, seed int64, curve func(time.Duration) float64, kills int) *Tracker {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	var containers []labContainer
	start := youngT0
	for i := 0; i < kills+1; i++ {
		age := time.Duration(0)
		for curve(age) < loopLimit && age < 2*time.Hour {
			age += time.Second
		}
		containers = append(containers, labContainer{start: start, kill: start.Add(age)})
		start = start.Add(age).Add(labBackoff[min(i, len(labBackoff)-1)])
	}
	running := func(at time.Time) (int, bool) {
		for i, c := range containers {
			if !at.Before(c.start) && at.Before(c.kill) {
				return i, true
			}
		}
		return 0, false
	}
	end := containers[kills-1].kill.Add(5 * time.Minute)
	// samples[i] holds container i's scrapes: a creation sample, then periodic.
	samples := make([][]labScrapeSample, len(containers))
	for i, c := range containers {
		samples[i] = []labScrapeSample{{at: c.start}}
	}
	var periodic []time.Time
	for at := youngT0.Add(time.Duration(rng.Intn(62)) * time.Second); at.Before(end); at = at.Add(labScrape) {
		periodic = append(periodic, at)
		i, ok := running(at)
		if !ok {
			continue
		}
		age := at.Sub(containers[i].start)
		usage := curve(age) + rng.NormFloat64()*labNoiseShare*loopLimit
		if i > 0 && age < labZeroSpan {
			usage = 0
		}
		samples[i] = append(samples[i], labScrapeSample{at: at, usage: usage})
	}
	// stale is when container i's series leaves the sum: the first periodic
	// scrape after its successor started.
	stale := func(i int) time.Time {
		if i+1 == len(containers) {
			return end
		}
		for _, at := range periodic {
			if at.After(containers[i+1].start) {
				return at
			}
		}
		return end
	}
	// read is the summed reading at poll time at, stamped with its oldest part.
	read := func(at time.Time) (labScrapeSample, bool) {
		var out labScrapeSample
		found := false
		for i := range containers {
			if at.Before(containers[i].start) || !at.Before(stale(i)) {
				continue
			}
			var latest labScrapeSample
			for _, smp := range samples[i] {
				if !smp.at.After(at) {
					latest = smp
				}
			}
			if !found || latest.at.Before(out.at) {
				out.at = latest.at
			}
			out.usage += latest.usage
			found = true
		}
		return out, found
	}
	tr := NewTracker()
	tr.SetOOMLoop(true)
	w, pod := "fab-oom/Deployment/loop", "fab-oom/loop-1"
	for at := youngT0; at.Before(end); at = at.Add(labPoll) {
		if i, ok := running(at); ok {
			if r, ok := read(at); ok {
				tr.ObserveYoung(w, pod, r.at, containers[i].start, r.usage, loopLimit)
			}
		}
		if at.Sub(youngT0)%labOOMPoll == 0 && !at.Before(containers[0].kill.Add(labReasonLag)) {
			tr.ObserveOOM(w, pod, true, at)
		}
	}
	return tr
}

// W1, lab inputs: with the scrape artifacts above, every kill is marked and
// the loop gets the verdict of its shape.
func TestOOMLoopLabInputs(t *testing.T) {
	w := "fab-oom/Deployment/loop"
	for _, tc := range []struct {
		name  string
		curve func(time.Duration) float64
		want  string
	}{
		{"undersized", saturatingCurve(1.35*loopLimit, 7*time.Minute), VerdictUndersized},
		{"leak", linearCurve(9), VerdictLeak},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for seed := int64(1); seed <= 5; seed++ {
				tr := simulateLabLoop(t, seed, tc.curve, 3)
				marked := 0
				for _, in := range tr.young.previous[w] {
					if in.OOM {
						marked++
					}
					for _, p := range in.Points {
						if p.Usage <= 0 || p.Age < 0 {
							t.Errorf("seed %d: recorded point %+v", seed, p)
						}
					}
				}
				if marked != 3 {
					t.Fatalf("seed %d: %d of 3 kills marked", seed, marked)
				}
				if got := tr.young.loops[w].loop.Verdict; got != tc.want {
					t.Errorf("seed %d: verdict %q, want %q", seed, got, tc.want)
				}
			}
		})
	}
}

// A zero reading is not a measurement: cAdvisor reports zero for a container
// it has not read yet.
func TestObserveYoungSkipsZero(t *testing.T) {
	tr := NewTracker()
	w, pod := "shop/Deployment/api", "shop/api-1"
	tr.ObserveYoung(w, pod, youngT0.Add(30*time.Second), youngT0, 0, loopLimit)
	tr.ObserveYoung(w, pod, youngT0.Add(92*time.Second), youngT0, 20*mib, loopLimit)
	if cur, _, _ := tr.YoungInputs(w, pod); len(cur.Points) != 1 || cur.Points[0].Usage != 20*mib {
		t.Fatalf("points %+v", cur.Points)
	}
}
