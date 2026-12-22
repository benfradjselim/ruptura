package audit

import (
	"context"
	"fmt"
	"slices"
	"time"
)

// queryRestartsAtStart gives the restart counters at the start of the period,
// asked one hour after it.
const queryRestartsAtStart = `min by (namespace, pod, container) (min_over_time(kube_pod_container_status_restarts_total[1h]))`

// stopCount is how often a workload stopped for one type of failure, and when
// it last did.
type stopCount struct {
	count int
	last  time.Time
}

// stopCounts is the one source of the number of stops of a workload and of the
// time of the last one, for every part of the report.
type stopCounts struct {
	// covered is zero when no history could be read: the counts then go back
	// to the start of each pod.
	covered time.Duration
	by      map[string]stopCount
}

func stopKey(workload, typ string) string { return workload + "|" + typ }

func (s stopCounts) of(workload, typ string) stopCount { return s.by[stopKey(workload, typ)] }

func (h history) stops() stopCounts {
	out := stopCounts{by: map[string]stopCount{}}
	if !h.from.IsZero() {
		out.covered = h.to.Sub(h.from)
	}
	for _, o := range h.items {
		if !o.isStop() {
			continue
		}
		typ, _ := kindOf(o.reason)
		known := out.by[stopKey(o.workload, typ)]
		if o.at.After(known.last) {
			known.last = o.at
		}
		out.by[stopKey(o.workload, typ)] = stopCount{count: known.count + o.count, last: known.last}
	}
	return out
}

// isStop separates the end of a container from a container that cannot start
// and from a node failure.
func (o occurrence) isStop() bool {
	typ, _ := kindOf(o.reason)
	return o.container != "" && (typ == IncidentOOM || typ == IncidentCrash || typ == IncidentExit || typ == IncidentRestart)
}

// startCounters returns the restart counter each container had when the period
// began. A container whose counter is not known is left out.
func startCounters(ctx context.Context, prom Prom, h history, c Cluster) (map[string]int, error) {
	out, older := map[string]int{}, false
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			if h.from.IsZero() || !p.Created.Before(h.from) {
				out[p.Ref()+"/"+ct.Name] = 0
				continue
			}
			older = older || (ct.Restarts > 0 && !ct.LastEndedAt.Before(h.from))
		}
	}
	if !older {
		return out, nil
	}
	at := h.from.Add(time.Hour)
	if at.After(c.Now) {
		at = c.Now
	}
	series, err := prom.QueryRange(ctx, queryRestartsAtStart, at, at, incidentStep)
	if err != nil {
		return out, fmt.Errorf("restart counters at the start of the period: %w", err)
	}
	for _, s := range series {
		key := podRef(s.Labels) + "/" + s.Labels["container"]
		if _, known := out[key]; !known && len(s.Points) > 0 {
			out[key] = int(s.Points[0].V)
		}
	}
	return out, nil
}

// completed aligns the history with the restart counter and the last
// termination Kubernetes gives for each container. The history misses the stops
// that happened while its metrics were not read.
func (h history) completed(c Cluster, started map[string]int) history {
	out := history{from: h.from, to: h.to, items: slices.Clone(h.items)}
	seen := map[string][]int{}
	for n, o := range out.items {
		if o.isStop() {
			seen[o.container] = append(seen[o.container], n)
		}
	}
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			if ct.LastEndedAt.IsZero() || ct.LastEndedAt.Before(h.from) {
				continue
			}
			key := p.Ref() + "/" + ct.Name
			counted := alignLast(out.items, seen[key], ct)
			missed := 0
			if start, known := started[key]; known {
				missed = ct.Restarts - start - counted
			}
			if missed <= 0 && !endsWith(out.items, seen[key], ct) {
				missed = 1
			}
			if missed > 0 {
				out.items = append(out.items, occurrence{workload: p.Workload(), container: key, level: LevelWorkload, reason: ct.LastReason, at: ct.LastEndedAt, count: missed})
			}
		}
	}
	return out
}

// alignLast corrects in items the stops of one container dated after its last
// termination: the history only dates a stop to the step that saw it. It
// returns how many stops the history has.
func alignLast(items []occurrence, stops []int, ct Container) int {
	counted := 0
	for _, n := range stops {
		counted += items[n].count
		if items[n].at.Before(ct.LastEndedAt) {
			continue
		}
		items[n].at = ct.LastEndedAt
		if ct.LastReason != "" {
			items[n].reason = ct.LastReason
		}
	}
	return counted
}

// endsWith says whether the history has the last termination of ct.
func endsWith(items []occurrence, stops []int, ct Container) bool {
	return slices.ContainsFunc(stops, func(n int) bool {
		return items[n].at.Equal(ct.LastEndedAt)
	})
}

// stopEvidence says why recurrent names a container, with the numbers the
// incidents show.
func (c Cluster) stopEvidence(workload string, ct Container) string {
	typ, _ := kindOf(ct.LastReason)
	stops, last, restarts := c.Stops.of(workload, typ), ct.LastEndedAt, fmt.Sprintf("%d restarts", ct.Restarts)
	if stops.count > 0 {
		last, restarts = stops.last, fmt.Sprintf("%d stops of the workload", stops.count)
		if c.Stops.covered > 0 {
			restarts += " in " + Human(c.Stops.covered)
		}
	}
	switch {
	case ct.Waiting == "CrashLoopBackOff" && ct.LastReason == "OOMKilled":
		return "CrashLoopBackOff after OOMKilled, " + restarts
	case ct.Waiting == "CrashLoopBackOff":
		return "CrashLoopBackOff, " + restarts + ", last reason " + orNone(ct.LastReason)
	}
	return "OOMKilled again " + Human(c.Now.Sub(last)) + " ago, " + restarts
}
