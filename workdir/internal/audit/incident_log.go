package audit

import (
	"context"
	"fmt"
	"math"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

const (
	// incidentStep is the resolution of the incident history. The queries below
	// look back by the same time, so consecutive steps count each restart once.
	incidentStep = 5 * time.Minute
	// incidentChunk bounds one range query, to spare a loaded Prometheus.
	incidentChunk = 3 * 24 * time.Hour

	seriesRestarts     = "kube_pod_container_status_restarts_total"
	gapIncidents       = "incident history"
	reasonNodeNotReady = "NodeNotReady"
	reasonCompleted    = "Completed"
)

// queryRestarts returns, at each step, the restarts since the step before, with
// the reason of the last one when it is known. A counter seen for the first
// time counts only when its pod is under an hour old: an older one was only
// out of sight.
const (
	restartsNow    = `max by (namespace, pod, container) (kube_pod_container_status_restarts_total)`
	restartsBefore = `max by (namespace, pod, container) (last_over_time(kube_pod_container_status_restarts_total[1h] offset 5m))`
	restartsNew    = `((` + restartsNow + ` - ` + restartsBefore + `) > 0 or ((` + restartsNow + ` > 0) unless ` + restartsBefore + `) and on (namespace, pod) (time() - max by (namespace, pod) (kube_pod_created) < 3600))`
	lastReason     = `(max by (namespace, pod, container, reason) (kube_pod_container_status_last_terminated_reason == 1))`

	queryRestarts = lastReason + ` * on (namespace, pod, container) group_left () ` + restartsNew + ` or (` + restartsNew + ` unless on (namespace, pod, container) ` + lastReason + `)`

	waitingFailure = `kube_pod_container_status_waiting_reason{reason=~"ImagePullBackOff|InvalidImageName|CreateContainerConfigError|CreateContainerError"}`
	queryWaiting   = `max by (namespace, pod, container, reason) (` + waitingFailure + ` == 1) unless max by (namespace, pod, container, reason) (max_over_time(` + waitingFailure + `[1h] offset 5m) == 1)`

	nodeReady     = `kube_node_status_condition{condition="Ready",status="true"}`
	queryNodeDown = `max by (node) (` + nodeReady + `) == 0 unless min by (node) (min_over_time(` + nodeReady + `[1h] offset 5m)) == 0`
	queryOwners   = `max by (namespace, pod, owner_kind, owner_name) (last_over_time(kube_pod_owner[15d]))`
)

var incidentQueries = []string{queryRestarts, queryWaiting, queryNodeDown}

// occurrence is one or more failures seen at one step.
type occurrence struct {
	workload string
	// container is ns/pod/container, empty for a node.
	container string
	level     string
	reason    string
	at        time.Time
	count     int
	// earlier marks stops that Kubernetes counted before the history began.
	earlier bool
}

// history is what was read of the past. from is zero when nothing was.
type history struct {
	from, to time.Time
	items    []occurrence
}

// incidentLog keeps the history between passes, so each pass reads only what is
// new.
type incidentLog struct{ known history }

// read brings the history up to c.Now and completes it with what Kubernetes
// says of the containers that still exist.
func (l *incidentLog) read(ctx context.Context, prom Prom, available bool, c Cluster) (history, []Gap) {
	known, gaps := l.update(ctx, prom, available, c)
	started, err := startCounters(ctx, prom, known, c)
	if err != nil && len(gaps) == 0 {
		gaps = []Gap{{What: gapIncidents, Reason: err.Error()}}
	}
	return known.completed(c, started).coveringNow(c.Now, len(gaps) == 0), gaps
}

// coveringNow ends at now a history too short for one whole step: Kubernetes
// alone tells what happened since it began.
func (h history) coveringNow(now time.Time, complete bool) history {
	if !complete || h.from.IsZero() || h.to.After(h.from) {
		return h
	}
	return history{from: h.from, to: now, items: h.items}
}

// update reads what is new. What it cannot read is a gap, and stays to be read
// at the next pass.
func (l *incidentLog) update(ctx context.Context, prom Prom, available bool, c Cluster) (history, []Gap) {
	if prom == nil || !available {
		return history{to: c.Now}, []Gap{{What: gapIncidents, Reason: "no restart history (" + seriesRestarts + "): only the last termination of each container is known"}}
	}
	next := l.known
	if next.from.IsZero() {
		depth := depthOf(ctx, prom, seriesRestarts, c.Now)
		if depth == 0 {
			return history{to: c.Now}, []Gap{{What: gapIncidents, Reason: "the age of the restart history could not be read: only the last termination of each container is known"}}
		}
		start := c.Now.Add(-depth)
		next = history{from: start, to: start}
	}
	next, err := next.extend(ctx, prom, c)
	next = next.since(c.Now.Add(-lookbackMax))
	l.known = next
	if err != nil {
		return next, []Gap{{What: gapIncidents, Reason: fmt.Sprintf("read only until %s: %v", next.to.UTC().Format(time.RFC3339), err)}}
	}
	return next, nil
}

// extend reads the whole steps between h.to and now, oldest first.
func (h history) extend(ctx context.Context, prom Prom, c Cluster) (history, error) {
	out := h
	for {
		start := out.to.Add(incidentStep)
		if start.After(c.Now) {
			return out, nil
		}
		span := min(c.Now.Sub(start), incidentChunk).Truncate(incidentStep)
		end := start.Add(span)
		found, err := occurrencesIn(ctx, prom, start, end, c.Pods)
		if err != nil {
			return out, err
		}
		out = history{from: out.from, to: end, items: append(out.items[:len(out.items):len(out.items)], found...)}
	}
}

func (h history) since(oldest time.Time) history {
	if !h.from.Before(oldest) {
		return h
	}
	if h.to.Before(oldest) {
		return history{from: oldest, to: oldest}
	}
	out := history{from: oldest, to: h.to}
	for _, o := range h.items {
		if !o.at.Before(oldest) {
			out.items = append(out.items, o)
		}
	}
	return out
}

func occurrencesIn(ctx context.Context, prom Prom, start, end time.Time, pods []Pod) ([]occurrence, error) {
	var series []sources.RangeSeries
	for _, q := range incidentQueries {
		got, err := prom.QueryRange(ctx, q, start, end, incidentStep)
		if err != nil {
			return nil, fmt.Errorf("incident history: %w", err)
		}
		series = append(series, got...)
	}
	owners, err := ownersOf(ctx, prom, series, pods)
	if err != nil {
		return nil, err
	}
	var out []occurrence
	for _, s := range series {
		base := occurrence{workload: owners[podRef(s.Labels)], container: podRef(s.Labels) + "/" + s.Labels["container"], level: LevelWorkload, reason: s.Labels["reason"]}
		if node := s.Labels["node"]; node != "" {
			base = occurrence{workload: node, level: LevelNode, reason: reasonNodeNotReady}
		}
		for _, p := range s.Points {
			out = append(out, base.seenAt(p))
		}
	}
	return out, nil
}

// seenAt is the occurrence at one point. A state, unlike a counter, has no
// meaningful value above or below one.
func (o occurrence) seenAt(p sources.Point) occurrence {
	o.at, o.count = time.Unix(int64(p.T), 0).UTC(), max(1, int(math.Round(p.V)))
	return o
}

func podRef(labels map[string]string) string { return labels["namespace"] + "/" + labels["pod"] }

// ownersOf names the workload of every pod in series. Pods already deleted are
// looked up in the history; one that is not there keeps its own name.
func ownersOf(ctx context.Context, prom Prom, series []sources.RangeSeries, pods []Pod) (map[string]string, error) {
	out := make(map[string]string, len(pods))
	for _, p := range pods {
		out[p.Ref()] = p.Workload()
	}
	missing := map[string]bool{}
	for _, s := range series {
		if ref := podRef(s.Labels); s.Labels["pod"] != "" && out[ref] == "" {
			missing[ref], out[ref] = true, ref
		}
	}
	if len(missing) == 0 {
		return out, nil
	}
	owners, err := prom.QueryVector(ctx, queryOwners)
	if err != nil {
		return nil, fmt.Errorf("owners of deleted pods: %w", err)
	}
	for _, s := range owners {
		name, _ := ownerOf(s.Labels["owner_kind"], s.Labels["owner_name"])
		if ref := podRef(s.Labels); missing[ref] && name != "" && name != "<none>" {
			out[ref] = s.Labels["namespace"] + "/" + name
		}
	}
	return out, nil
}
