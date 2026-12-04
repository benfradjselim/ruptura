package failuremodes

import "time"

const (
	// youngMaxIncarnations is how many finished incarnations are kept per
	// workload for the young-pod path.
	youngMaxIncarnations = 5
	// youngHistoryTTL is how long a finished incarnation stays usable.
	youngHistoryTTL = 24 * time.Hour
	// incarnationMaxPoints bounds the samples kept per incarnation: about
	// 9 h at the lab's 62 s, more than any OOM loop the analysis reads.
	incarnationMaxPoints = 512
	// oomMarkWindow is how soon after an incarnation is known to have ended
	// an OOM report names it: the last termination is the latest incarnation
	// filed.
	oomMarkWindow = 3 * time.Minute
)

// YoungPoint is one memory sample of an incarnation, by age since its
// container started.
type YoungPoint struct {
	Age      time.Duration
	Usage    float64
	Capacity float64
}

// Incarnation is one container run: its samples up to its end, the pod it
// ran in, and whether it ended in an OOM kill. The young-pod path reads only
// its first saturationMinSpan; the OOM loop analysis reads it whole.
type Incarnation struct {
	Start  time.Time
	Points []YoungPoint
	Pod    string
	OOM    bool
	seen   time.Time
	last   time.Time
	// ended is when the incarnation is known to have ended: the start of the
	// next one, or its last reading when its pod went away.
	ended time.Time
}

// youngPart returns the samples of an incarnation taken in its first
// saturationMinSpan, the part the young-pod path reads.
func youngPart(in Incarnation) Incarnation {
	out := in
	out.Points = nil
	for _, p := range in.Points {
		if p.Age <= saturationMinSpan {
			out.Points = append(out.Points, p)
		}
	}
	return out
}

// youngState holds the inputs of the young-pod path: the current incarnation
// of each pod, and the finished ones of each workload.
type youngState struct {
	// enabled turns on the young-pod estimates. The inputs are recorded
	// either way, so history exists when the path is turned on.
	enabled bool
	// loopEnabled turns on the OOM loop analysis; loops holds its answer per
	// workload and the time of the kill it was made on.
	loopEnabled bool
	loops       map[string]loopResult
	current     map[string]*Incarnation
	workload    map[string]string
	previous    map[string][]Incarnation
	estimates   map[string]youngForecast
}

// youngForecast is the latest young-path estimate of a pod and when it was made.
type youngForecast struct {
	estimate Estimate
	at       time.Time
}

type loopResult struct {
	loop   OOMLoop
	killAt time.Time
}

func newYoungState() youngState {
	return youngState{current: map[string]*Incarnation{}, workload: map[string]string{}, previous: map[string][]Incarnation{},
		estimates: map[string]youngForecast{}, loops: map[string]loopResult{}}
}

// markOOM marks the latest filed incarnation of a pod as OOM killed when it
// ended within oomMarkWindow before at, and analyzes the workload's loop.
func (y *youngState) markOOM(workload, pod string, at time.Time) {
	list := y.previous[workload]
	for i := len(list) - 1; i >= 0; i-- {
		in := &list[i]
		if in.Pod != pod {
			continue
		}
		if in.OOM || at.Before(in.ended) || at.Sub(in.ended) > oomMarkWindow {
			return
		}
		in.OOM = true
		if y.loopEnabled {
			if loop, ok := analyzeOOMLoop(list, at, workloadSeed(workload)); ok {
				y.loops[workload] = loopResult{loop: loop, killAt: in.last}
			}
		}
		return
	}
}

// loopEstimate is the OOM loop answer of a workload to show at now: only an
// undersized or leak verdict, while the last kill is recent. An unknown
// verdict shows nothing, and the workload keeps its ordinary OOM result.
func (y *youngState) loopEstimate(workload string, now time.Time) (Estimate, bool) {
	r, ok := y.loops[workload]
	if !ok || !y.loopEnabled || r.loop.Verdict == VerdictUnknown || now.Sub(r.killAt) > oomRecentWindow {
		return Estimate{}, false
	}
	return Estimate{Mode: ModeOOMLoop, Confidence: 1, Loop: r.loop, Usage: r.loop.Plateau}, true
}

// ObserveYoung records a memory sample taken at at of a container started at
// started. A new start time files the pod's previous incarnation under its
// workload. A sample read again, one taken before the start, and a zero
// reading (cAdvisor's value for a container it has not read yet) are not
// recorded.
func (t *Tracker) ObserveYoung(workload, pod string, at, started time.Time, usage, capacity float64) {
	t.mu.Lock()
	defer t.mu.Unlock()
	y := &t.young
	cur, ok := y.current[pod]
	if ok && !cur.Start.Equal(started) {
		y.file(y.workload[pod], *cur, started)
		delete(y.estimates, pod)
		ok = false
	}
	if !ok {
		cur = &Incarnation{Start: started, Pod: pod}
		y.current[pod] = cur
	}
	y.workload[pod] = workload
	cur.seen = at
	age := at.Sub(started)
	if age < 0 || usage <= 0 || !at.After(cur.last) || len(cur.Points) >= incarnationMaxPoints {
		return
	}
	cur.last = at
	cur.Points = append(cur.Points, YoungPoint{Age: age, Usage: usage, Capacity: capacity})
	// The young-pod path reads only the first saturationMinSpan, as before the
	// whole curve was kept.
	if !y.enabled || age > saturationMinSpan {
		return
	}
	previous := make([]Incarnation, len(y.previous[workload]))
	for i, in := range y.previous[workload] {
		previous[i] = youngPart(in)
	}
	if est, ok := youngEstimate(youngPart(*cur), previous); ok {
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

// file adds a finished incarnation, known to have ended at ended, to its
// workload, keeping the most recent.
func (y *youngState) file(workload string, in Incarnation, ended time.Time) {
	if len(in.Points) == 0 {
		return
	}
	in.ended = ended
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
			y.file(y.workload[pod], *cur, cur.seen)
			delete(y.current, pod)
			delete(y.workload, pod)
			delete(y.estimates, pod)
		}
	}
	oldest := cutoff.Add(-youngHistoryTTL)
	for workload, r := range y.loops {
		if r.killAt.Before(oldest) {
			delete(y.loops, workload)
		}
	}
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
