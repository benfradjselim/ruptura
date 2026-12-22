package audit

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	// unknownNeedRatio is the peak from which the limit itself hides what the
	// container needs.
	unknownNeedRatio = 0.95
	// headroomFactor is the room a recommended limit leaves above the peak.
	headroomFactor = 1.2

	leakAction = "Find the leak first (heap profile, recent release); a higher limit only buys time"
	leakCause  = "Memory rises without coming back down: a leak is the likely cause"
	leakEffect = "Once the leak is fixed memory levels off and the deadline goes away; with a higher limit alone the kill comes back later"
)

// Advice is what stands behind the action of an entry.
type Advice struct {
	// Cause is the probable cause, or says that it is not known.
	Cause string `json:"cause"`
	// Command only reads the cluster.
	Command string `json:"command"`
	// Effect is what to expect from the action.
	Effect string `json:"effect"`
	// PeakRatio is the highest memory peak over the limit. With HeadroomFactor
	// it gives RecommendedLimit, left out when the real need is not known.
	PeakRatio        float64 `json:"peakRatio,omitempty"`
	HeadroomFactor   float64 `json:"headroomFactor,omitempty"`
	RecommendedLimit string  `json:"recommendedLimit,omitempty"`
}

// adviser holds the facts of one pass the advice is drawn from.
type adviser struct {
	pods    map[string][]Pod
	series  Series
	killed  map[string]bool
	leaking map[string]bool
	cli     func(string) string
}

func newAdviser(in Input, risks []Risk, ongoing []Ongoing) adviser {
	a := adviser{pods: map[string][]Pod{}, series: in.Cluster.Series, killed: map[string]bool{}, leaking: map[string]bool{}, cli: cliOf(in.Coverage.Platform)}
	for _, p := range in.Cluster.Pods {
		a.pods[p.Workload()] = append(a.pods[p.Workload()], p)
	}
	for _, kills := range []map[string]time.Time{in.OOMKills, oomKills(in.Cluster)} {
		for workload := range kills {
			a.killed[workload] = true
		}
	}
	for _, r := range risks {
		if isLeak(r) {
			a.leaking[r.Workload] = true
		}
	}
	for _, o := range ongoing {
		if o.Level != LevelWorkload {
			continue
		}
		for _, card := range append([]string{o.Card}, o.Cards...) {
			a.killed[o.Workload] = a.killed[o.Workload] || strings.Contains(strings.ToLower(card), "oom")
			a.leaking[o.Workload] = a.leaking[o.Workload] || card == "saturation" || card == "release_regression"
		}
	}
	return a
}

func isLeak(r Risk) bool {
	return r.Level == LevelWorkload && (slices.Contains(append([]string{r.ID}, r.Rules...), "W3") ||
		(r.ID == liveID && (r.Card == "saturation" || r.Card == "release_regression")))
}

// cliOf writes commands for oc on OpenShift and kubectl elsewhere.
func cliOf(platform string) func(string) string {
	if platform != "kubernetes" {
		return func(command string) string { return command }
	}
	return func(command string) string {
		if rest, isAdm := strings.CutPrefix(command, "oc adm "); isAdm {
			return "kubectl " + rest
		}
		return "kubectl " + strings.TrimPrefix(command, "oc ")
	}
}

func (a adviser) risks(in []Risk) []Risk {
	out := make([]Risk, len(in))
	for i, r := range in {
		action, advice := a.forRisk(r)
		advice.Command = a.cli(advice.Command)
		r.Action, r.Advice = action, &advice
		out[i] = r
	}
	return out
}

func (a adviser) ongoing(in []Ongoing) []Ongoing {
	out := make([]Ongoing, len(in))
	for i, o := range in {
		action, advice := a.forOngoing(o)
		advice.Command = a.cli(advice.Command)
		o.Action, o.Advice = action, &advice
		out[i] = o
	}
	return out
}

func (a adviser) forRisk(r Risk) (string, Advice) {
	s := involvedIn(r.Level, r.Workload, r.Target, r.Objects, r.Action, a.pods[r.Workload])
	switch {
	case r.Level != LevelWorkload:
		return r.Action, objectAdvice(r.ID, s)
	case r.ID == "W3" || (r.ID == liveID && r.Card == "saturation"):
		return leakAction, a.leak(s)
	case r.ID == "W2":
		return a.peak(s)
	case r.ID == "W1":
		return a.noLimit(s, r.Action)
	case r.ID == liveID && r.Card == "recurrent_failure" && a.killed[r.Workload]:
		return a.oomKill(s)
	}
	return r.Action, cardAdvice(r.Card, s)
}

func (a adviser) forOngoing(o Ongoing) (string, Advice) {
	s := involvedIn(o.Level, o.Workload, o.Target, o.Objects, o.Action, a.pods[o.Workload])
	switch {
	case o.Level != LevelWorkload:
		return o.Action, objectAdvice("", s)
	case o.Card == "saturation":
		return leakAction, a.leak(s)
	case strings.Contains(strings.ToLower(o.Card), "oom"):
		return a.oomKill(s)
	}
	return o.Action, cardAdvice(o.Card, s)
}

func (a adviser) leak(s involved) Advice {
	return Advice{Cause: leakCause, Command: s.top(a.hottest(s).pod.Name), Effect: leakEffect}
}

// oomKill never sizes a limit: the kill cut the peak short.
func (a adviser) oomKill(s involved) (string, Advice) {
	if a.leaking[s.workload] {
		return leakAction, Advice{Cause: leakCause + ", and the limit was already reached", Command: s.previousLogs(), Effect: leakEffect}
	}
	return "Find what uses the memory before changing the limit; if you raise it, do it in steps and watch the next peak", Advice{
		Cause:   "The container was killed at its memory limit, so its real need is unknown",
		Command: s.previousLogs(),
		Effect:  "The kills stop once the limit is above the real need; if they come back, memory is not bounded and the cause is in the application",
	}
}

func (a adviser) peak(s involved) (string, Advice) {
	if a.killed[s.workload] {
		return a.oomKill(s)
	}
	top := a.hottest(s)
	advice := Advice{Command: s.top(top.pod.Name), Effect: "The next peak of the same size stays under the limit"}
	if top.ratio() == 0 || top.history < FloorPeak {
		advice.Cause = fmt.Sprintf("Peaks come close to the limit, but only %s of samples exist", Human(top.history))
		return "Wait for a full day of samples before sizing the limit", advice
	}
	advice.PeakRatio = math.Round(top.ratio()*1000) / 1000
	limit := sizeText(top.container.MemLimit)
	if top.ratio() >= unknownNeedRatio {
		advice.Cause = fmt.Sprintf("The highest peak reached %s of the %s limit of container %s: its real need is unknown", percent(top.ratio()), limit, top.container.Name)
		advice.Effect = "Knowing what makes the peak tells whether to fix it or to size the limit"
		return "Find what makes the peak before changing the limit; if you raise it, do it in steps and watch the next peak", advice
	}
	advice.Cause = fmt.Sprintf("The highest peak reached %s of the %s limit of container %s over %s", percent(top.ratio()), limit, top.container.Name, Human(top.history))
	advice.HeadroomFactor, advice.RecommendedLimit = headroomFactor, recommendedLimit(top.peak)
	return fmt.Sprintf("Set the memory limit of container %s to %s, after checking that the node has room; the change restarts the pods", top.container.Name, advice.RecommendedLimit), advice
}

// noLimit gives each container without a limit its observed peak plus the
// headroom, once a full day was seen.
func (a adviser) noLimit(s involved, fallback string) (string, Advice) {
	advice := Advice{
		Cause:   "The pod spec sets no memory limit",
		Command: s.top(a.hottest(s).pod.Name),
		Effect:  "One pod can no longer take all the memory of its node; above its limit only that container is killed",
	}
	if len(s.pods) == 0 {
		return fallback, advice
	}
	if a.leaking[s.workload] || a.killed[s.workload] {
		return "Find why memory grows before setting a limit: the real need is unknown", advice
	}
	peaks := a.unlimited(s)
	var sizes []string
	for _, name := range sortedKeys(peaks) {
		if peaks[name].history < FloorPeak {
			return "Measure memory over a full day, then set a limit above the observed peak", advice
		}
		sizes = append(sizes, name+": "+recommendedLimit(peaks[name].peak))
	}
	if len(sizes) == 0 {
		return fallback, advice
	}
	advice.HeadroomFactor = headroomFactor
	if len(sizes) == 1 {
		for _, m := range peaks {
			advice.RecommendedLimit = recommendedLimit(m.peak)
		}
	}
	return "Set a memory limit of at least " + strings.Join(sizes, ", ") + "; the change restarts the pods", advice
}

// memory is what was measured on one container.
type memory struct {
	pod       Pod
	container Container
	peak      float64
	history   time.Duration
}

func (m memory) ratio() float64 {
	if m.container.MemLimit <= 0 {
		return 0
	}
	return m.peak / m.container.MemLimit
}

func (a adviser) measure(p Pod, ct Container) memory {
	series := a.series.ContainerMem[p.Ref()+"/"+ct.Name]
	out := memory{pod: p, container: ct, history: span(series)}
	for _, sample := range series {
		out.peak = max(out.peak, sample.Ratio)
	}
	return out
}

// hottest is the container closest to its limit, else the one with the
// highest peak.
func (a adviser) hottest(s involved) memory {
	var out memory
	for i, p := range s.pods {
		for j, ct := range p.Containers {
			m := a.measure(p, ct)
			if (i == 0 && j == 0) || m.ratio() > out.ratio() || (m.ratio() == out.ratio() && m.peak > out.peak) {
				out = m
			}
		}
	}
	return out
}

// unlimited is the highest peak of each container without a limit, with the
// longest history among the pods of the workload.
func (a adviser) unlimited(s involved) map[string]memory {
	out := map[string]memory{}
	for _, p := range s.pods {
		for _, ct := range p.Containers {
			if ct.MemLimit > 0 {
				continue
			}
			m, before := a.measure(p, ct), out[ct.Name]
			m.peak, m.history = max(m.peak, before.peak), max(m.history, before.history)
			out[ct.Name] = m
		}
	}
	return out
}

// recommendedLimit is the peak plus the headroom, as a quantity.
func recommendedLimit(peak float64) string {
	return fmt.Sprintf("%dMi", int64(math.Ceil(peak*headroomFactor/mib)))
}
