package failuremodes

import "time"

const (
	// youngMaxIncarnations is how many finished incarnations are kept per
	// workload for the young-pod path.
	youngMaxIncarnations = 5
	// youngHistoryTTL is how long a finished incarnation stays usable.
	youngHistoryTTL = 24 * time.Hour
)

// YoungPoint is one memory sample of an incarnation, by age since its
// container started.
type YoungPoint struct {
	Age      time.Duration
	Usage    float64
	Capacity float64
}

// Incarnation is the young part of one container run: the samples taken in
// its first saturationMinSpan, before the saturation detector may estimate.
type Incarnation struct {
	Start  time.Time
	Points []YoungPoint
	seen   time.Time
	last   time.Time
}

// youngState holds the inputs of the young-pod path: the current incarnation
// of each pod, and the finished ones of each workload.
type youngState struct {
	// enabled turns on the young-pod estimates. The inputs are recorded
	// either way, so history exists when the path is turned on.
	enabled   bool
	current   map[string]*Incarnation
	workload  map[string]string
	previous  map[string][]Incarnation
	estimates map[string]youngForecast
}

// youngForecast is the latest young-path estimate of a pod and when it was made.
type youngForecast struct {
	estimate Estimate
	at       time.Time
}

func newYoungState() youngState {
	return youngState{current: map[string]*Incarnation{}, workload: map[string]string{}, previous: map[string][]Incarnation{},
		estimates: map[string]youngForecast{}}
}

// ObserveYoung records a memory sample taken at at of a container started at
// started. A new start time files the pod's previous incarnation under its
// workload. Samples older than saturationMinSpan, and a sample read again,
// are not recorded.
func (t *Tracker) ObserveYoung(workload, pod string, at, started time.Time, usage, capacity float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	y := &t.young
	cur, ok := y.current[pod]
	if ok && !cur.Start.Equal(started) {
		y.file(y.workload[pod], *cur)
		delete(y.estimates, pod)
		ok = false
	}
	if !ok {
		cur = &Incarnation{Start: started}
		y.current[pod] = cur
	}
	y.workload[pod] = workload
	cur.seen = at
	age := at.Sub(started)
	if age < 0 || age > saturationMinSpan || !at.After(cur.last) {
		return
	}
	cur.last = at
	cur.Points = append(cur.Points, YoungPoint{Age: age, Usage: usage, Capacity: capacity})
	if !y.enabled {
		return
	}
	if est, ok := youngEstimate(*cur, y.previous[workload]); ok {
		est.Pod = pod
		y.estimates[pod] = youngForecast{estimate: est, at: at}
	} else {
		delete(y.estimates, pod)
	}
}

// SetYoungPath turns the young-pod OOM estimates on or off. It is off by
// default until the pre-registered Phase 0.5 test is passed.
func (t *Tracker) SetYoungPath(enabled bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.young.enabled = enabled
	if !enabled {
		t.young.estimates = map[string]youngForecast{}
	}
}

// YoungInputs returns the current incarnation of a pod, ok=false when none is
// recorded, and the finished incarnations of its workload, oldest first.
func (t *Tracker) YoungInputs(workload, pod string) (Incarnation, []Incarnation, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	prev := append([]Incarnation(nil), t.young.previous[workload]...)
	cur, ok := t.young.current[pod]
	if !ok {
		return Incarnation{}, prev, false
	}
	return copyIncarnation(*cur), prev, true
}

func copyIncarnation(in Incarnation) Incarnation {
	in.Points = append([]YoungPoint(nil), in.Points...)
	return in
}

// file adds a finished incarnation to its workload, keeping the most recent.
func (y *youngState) file(workload string, in Incarnation) {
	if len(in.Points) == 0 {
		return
	}
	list := append(y.previous[workload], copyIncarnation(in))
	if over := len(list) - youngMaxIncarnations; over > 0 {
		list = list[over:]
	}
	y.previous[workload] = list
}

// prune files the incarnations of pods not seen since cutoff and drops
// finished incarnations older than youngHistoryTTL.
func (y *youngState) prune(cutoff time.Time) {
	for pod, cur := range y.current {
		if cur.seen.Before(cutoff) {
			y.file(y.workload[pod], *cur)
			delete(y.current, pod)
			delete(y.workload, pod)
			delete(y.estimates, pod)
		}
	}
	oldest := cutoff.Add(-youngHistoryTTL)
	for workload, list := range y.previous {
		kept := list[:0:0]
		for _, in := range list {
			if !in.Start.Before(oldest) {
				kept = append(kept, in)
			}
		}
		if len(kept) == 0 {
			delete(y.previous, workload)
			continue
		}
		y.previous[workload] = kept
	}
}
