package audit

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// Catalog cards behind each risk.
const (
	CardNoMemoryLimit  = "pod-without-memory-limit"
	CardLimitBelowPeak = "memory-limit-below-peak"
	CardMemoryToLimit  = "memory-leak-to-oom"
	CardOOMLoop        = "oom-crash-loop"
	CardCrashLoop      = "crash-loop"
	CardDiskFilling    = "node-filesystem-filling"
	CardOvercommit     = "eviction-node-memory-pressure"
	CardVolumeFilling  = "persistent-volume-filling"
	CardQuotaExhausted = "resource-quota-exhausted"
	CardNoLimitRange   = "namespace-without-limitrange"
	CardPDBBlocksDrain = "pdb-blocks-drain"
	CardNMinusOne      = "cluster-n-minus-1-capacity"
	maxExposed         = 5
	peakRatio          = 0.9
	peakQuantile       = 0.99
	recurrentRestarts  = 3
	recurrentWithin    = 24 * time.Hour
	// forgottenRestarts marks a failure left alone long enough to pile up
	// restarts.
	forgottenRestarts = 10
)

// Evaluate runs every rule on one pass of the cluster and returns the risks
// with a deadline, the configuration findings and the ongoing failures the
// rules themselves see (W4).
func Evaluate(c Cluster) (risks, findings []Risk, ongoing []Ongoing) {
	add := func(rs []Risk) {
		for _, r := range rs {
			if r.Deadline != nil || r.Calibration != "" {
				risks = append(risks, r)
			} else {
				findings = append(findings, r)
			}
		}
	}
	add(noMemoryLimit(c))
	add(limitBelowPeak(c))
	add(memoryToLimit(c))
	add(diskFilling(c))
	add(volumeFilling(c))
	add(overcommit(c))
	add(quotaExhausted(c))
	add(noLimitRange(c))
	add(pdbBlocksDrain(c))
	add(nMinusOne(c))
	return risks, findings, recurrentFailures(c)
}

// W1: containers without a memory limit, with a deadline when their node's
// memory trends to its allocatable.
func noMemoryLimit(c Cluster) []Risk {
	byWorkload := map[string][]Pod{}
	for _, p := range c.Pods {
		if p.Phase == "Running" && withoutMemLimit(p) {
			byWorkload[p.Workload()] = append(byWorkload[p.Workload()], p)
		}
	}
	var out []Risk
	for _, workload := range sortedKeys(byWorkload) {
		pods := byWorkload[workload]
		base := Risk{
			ID: "W1", Level: LevelWorkload, Target: workload, Workload: workload, Card: CardNoMemoryLimit,
			Severity: SeverityWarning,
			Summary:  fmt.Sprintf("%d running pod(s) without a memory limit can use all the memory of their node", len(pods)),
			Evidence: []Evidence{{Query: "pod spec", Value: "no resources.limits.memory on " + pods[0].Ref()}},
			Action:   "Set a memory limit near the observed peak, or a LimitRange default in the namespace",
		}
		if risk, ok := nodeTrend(c, base, pods[0].Node); ok {
			out = append(out, risk)
			continue
		}
		out = append(out, base)
	}
	return out
}

func withoutMemLimit(p Pod) bool {
	for _, ct := range p.Containers {
		if ct.MemLimit <= 0 {
			return true
		}
	}
	return false
}

// nodeTrend is the deadline of a node's pod memory reaching its allocatable.
func nodeTrend(c Cluster, base Risk, node string) (Risk, bool) {
	alloc := nodeAlloc(c, node)
	series := c.Series.NodeMemBytes[node]
	if alloc <= 0 || len(series) == 0 {
		return Risk{}, false
	}
	ratios := make([]failuremodes.Sample, len(series))
	for i, s := range series {
		ratios[i] = failuremodes.Sample{At: s.At, Ratio: s.Ratio / alloc}
	}
	base.Evidence = append(base.Evidence, Evidence{Query: QueryNodeMem, Value: "node " + node + ", allocatable " + sizeText(alloc)})
	return trendRisk(base, ratios, FloorNodeTrend, c.Now)
}

func nodeAlloc(c Cluster, name string) float64 {
	for _, n := range c.Nodes {
		if n.Name == name {
			return n.AllocMem
		}
	}
	return 0
}

// W2: a memory limit below the peaks seen over the lookback.
func limitBelowPeak(c Cluster) []Risk {
	var out []Risk
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			if ct.MemLimit <= 0 {
				continue
			}
			// Already killed again and again: that is an ongoing failure, and
			// the hour of a past peak does not date the next kill.
			if card, _ := recurrent(ct, c.Now); card == CardOOMLoop {
				continue
			}
			key := p.Ref() + "/" + ct.Name
			series := c.Series.ContainerMem[key]
			if len(series) < 2 {
				continue
			}
			peak, at := quantile(series, peakQuantile)
			ratio := peak / ct.MemLimit
			if ratio < peakRatio || ratio >= 1 {
				continue
			}
			out = append(out, peakRisk(c, p, ct, series, ratio, at))
		}
	}
	return out
}

func peakRisk(c Cluster, p Pod, ct Container, series []failuremodes.Sample, ratio float64, peakAt time.Time) Risk {
	history := span(series)
	risk := Risk{
		ID: "W2", Level: LevelWorkload, Target: p.Ref() + "/" + ct.Name, Workload: p.Workload(), Card: CardLimitBelowPeak,
		Summary:  fmt.Sprintf("peak memory reaches %s of the %s limit: the next peak may be killed", percent(ratio), sizeText(ct.MemLimit)),
		Evidence: []Evidence{{Query: QueryContainerMem, Value: fmt.Sprintf("p99 %s over %s", percent(ratio), Human(history))}},
		Action:   "Find what makes the peak, or size the limit above it",
		History:  Duration(history),
	}
	if history < FloorPeak {
		ready := c.Now.Add(FloorPeak - history)
		risk.Calibration, risk.ReadyAt, risk.Severity, risk.Confidence = Calibrating, &ready, SeverityInfo, ConfidenceLow
		return risk
	}
	next := nextTimeOfDay(peakAt, c.Now)
	risk.Deadline = &next
	risk.Calibration = Ready
	risk.Confidence = confidence(history, 0)
	risk.Severity = severity(next.Sub(c.Now))
	return risk
}

// nextTimeOfDay is the next time after now at the same time of day as at.
func nextTimeOfDay(at, now time.Time) time.Time {
	at = at.In(now.Location())
	next := time.Date(now.Year(), now.Month(), now.Day(), at.Hour(), at.Minute(), 0, 0, now.Location())
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	return next
}

// quantile returns the q quantile of the values and the time of that sample.
func quantile(series []failuremodes.Sample, q float64) (float64, time.Time) {
	sorted := append([]failuremodes.Sample(nil), series...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Ratio < sorted[j].Ratio })
	i := int(q * float64(len(sorted)-1))
	return sorted[i].Ratio, sorted[i].At
}

// W3: working set trending to the memory limit.
func memoryToLimit(c Cluster) []Risk {
	var out []Risk
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			if ct.MemLimit <= 0 {
				continue
			}
			key := p.Ref() + "/" + ct.Name
			series := c.Series.ContainerMem[key]
			if len(series) == 0 {
				continue
			}
			ratios := make([]failuremodes.Sample, len(series))
			for i, s := range series {
				ratios[i] = failuremodes.Sample{At: s.At, Ratio: s.Ratio / ct.MemLimit}
			}
			base := Risk{
				ID: "W3", Level: LevelWorkload, Target: key, Workload: p.Workload(), Card: CardMemoryToLimit,
				Summary:  "memory keeps rising towards the " + sizeText(ct.MemLimit) + " limit",
				Evidence: []Evidence{{Query: QueryContainerMem}},
				Action:   leakAction,
			}
			// Under its floor a working set cannot tell a leak from a sawtooth,
			// so W3 is not listed while it calibrates on history alone.
			risk, ok := trendRisk(base, ratios, FloorContainerTrend, c.Now)
			if ok && time.Duration(risk.History) >= FloorContainerTrend {
				out = append(out, risk)
			}
		}
	}
	return out
}

// W4: OOM kills or crash loops that keep coming back.
func recurrentFailures(c Cluster) []Ongoing {
	var out []Ongoing
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			card, why := recurrent(ct, c.Now)
			if card == "" {
				continue
			}
			out = append(out, Ongoing{
				Card: card, Level: LevelWorkload, Target: p.Ref() + "/" + ct.Name, Workload: p.Workload(), Kind: "detected",
				Evidence:  []string{why},
				Action:    "Read the last logs and the termination reason, then fix the cause or the limit",
				Forgotten: ct.Restarts >= forgottenRestarts,
			})
		}
	}
	return out
}

func recurrent(ct Container, now time.Time) (card, why string) {
	switch {
	case ct.Waiting == "CrashLoopBackOff" && ct.LastReason == "OOMKilled":
		return CardOOMLoop, fmt.Sprintf("CrashLoopBackOff after OOMKilled, %d restarts", ct.Restarts)
	case ct.Waiting == "CrashLoopBackOff":
		return CardCrashLoop, fmt.Sprintf("CrashLoopBackOff, %d restarts, last reason %s", ct.Restarts, orNone(ct.LastReason))
	case ct.LastReason == "OOMKilled" && ct.Restarts >= recurrentRestarts && now.Sub(ct.LastEndedAt) < recurrentWithin:
		return CardOOMLoop, fmt.Sprintf("OOMKilled again %s ago, %d restarts", Human(now.Sub(ct.LastEndedAt)), ct.Restarts)
	}
	return "", ""
}

// N1: node filesystem filling.
func diskFilling(c Cluster) []Risk {
	var out []Risk
	for _, key := range sortedKeys(c.Series.DiskUsed) {
		base := Risk{
			ID: "N1", Level: LevelNode, Target: key, Card: CardDiskFilling,
			Summary:  "filesystem is filling up; pods are evicted and the node stops at the kubelet threshold",
			Evidence: []Evidence{{Query: QueryDiskUsed}},
			Action:   "Find what writes (logs, images, emptyDir), clean images, or grow the disk before the deadline",
		}
		if risk, ok := horizonTrend(base, c.Series.DiskUsed[key], FloorDiskTrend, c.Now); ok {
			out = append(out, risk)
		}
	}
	return out
}

// NS3: a persistent volume that fills up, with the date.
func volumeFilling(c Cluster) []Risk {
	var out []Risk
	for _, key := range sortedKeys(c.Series.VolumeUsed) {
		base := Risk{
			ID: "NS3", Level: LevelNamespace, Target: key, Card: CardVolumeFilling,
			Summary:  "persistent volume is filling up: writes fail when it is full",
			Evidence: []Evidence{{Query: QueryVolumeUsed}},
			Action:   "Clean what the application writes or grow the volume before the deadline",
		}
		if risk, ok := horizonTrend(base, c.Series.VolumeUsed[key], FloorDiskTrend, c.Now); ok {
			out = append(out, risk)
		}
	}
	return out
}

// N2: memory limits or requests above allocatable, with who goes first.
func overcommit(c Cluster) []Risk {
	var out []Risk
	for _, n := range c.Nodes {
		pods := podsOn(c, n.Name)
		var limits, requests float64
		for _, p := range pods {
			for _, ct := range p.Containers {
				limits += ct.MemLimit
				requests += ct.MemRequest
			}
		}
		if n.AllocMem <= 0 || (limits <= n.AllocMem && requests <= n.AllocMem) {
			continue
		}
		order := evictionOrder(c, pods)
		if len(order) > maxExposed {
			order = order[:maxExposed]
		}
		out = append(out, Risk{
			ID: "N2", Level: LevelNode, Target: n.Name, Card: CardOvercommit, Severity: SeverityWarning,
			Summary:  fmt.Sprintf("memory limits add up to %s and requests to %s of the allocatable: under pressure the kubelet evicts pods", percent(limits/n.AllocMem), percent(requests/n.AllocMem)),
			Evidence: []Evidence{{Query: "pod specs on the node", Value: fmt.Sprintf("limits %s, requests %s, allocatable %s", sizeText(limits), sizeText(requests), sizeText(n.AllocMem))}},
			Exposed:  order,
			Action:   "Set requests close to real use on the first pods listed, or move workloads to other nodes",
		})
	}
	return out
}

func podsOn(c Cluster, node string) []Pod {
	var out []Pod
	for _, p := range c.Pods {
		if p.Node == node && p.Phase == "Running" {
			out = append(out, p)
		}
	}
	return out
}

// evictionOrder ranks pods as the kubelet evicts them under memory pressure:
// QoS class first, then usage above request.
func evictionOrder(c Cluster, pods []Pod) []string {
	rank := map[string]int{QoSBestEffort: 0, QoSBurstable: 1, QoSGuaranteed: 2}
	type entry struct {
		ref   string
		class int
		above float64
	}
	entries := make([]entry, 0, len(pods))
	for _, p := range pods {
		var above float64
		for _, ct := range p.Containers {
			above += lastValue(c.Series.ContainerMem[p.Ref()+"/"+ct.Name]) - ct.MemRequest
		}
		class, ok := rank[p.QoS]
		if !ok {
			class = 1
		}
		entries = append(entries, entry{p.Ref(), class, above})
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].class != entries[j].class {
			return entries[i].class < entries[j].class
		}
		return entries[i].above > entries[j].above
	})
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.ref
	}
	return out
}

func lastValue(series []failuremodes.Sample) float64 {
	var last failuremodes.Sample
	for _, s := range series {
		if s.At.After(last.At) {
			last = s
		}
	}
	return last.Ratio
}

// NS1: a ResourceQuota running out.
func quotaExhausted(c Cluster) []Risk {
	var out []Risk
	for _, key := range sortedKeys(c.Series.QuotaUsed) {
		ns, _, _ := strings.Cut(key, "/")
		base := Risk{
			ID: "NS1", Level: LevelNamespace, Target: key, Card: CardQuotaExhausted,
			Summary:  "quota use keeps rising: new pods and deployments in " + ns + " will be refused when it is full",
			Evidence: []Evidence{{Query: QueryQuotaUsed}},
			Action:   "Clean unused objects in the namespace or raise the quota before the deadline",
		}
		if risk, ok := trendRisk(base, c.Series.QuotaUsed[key], FloorQuotaTrend, c.Now); ok {
			out = append(out, risk)
		}
	}
	return out
}

// NS2: a namespace without LimitRange that runs pods without memory limit.
func noLimitRange(c Cluster) []Risk {
	counts := map[string]int{}
	for _, p := range c.Pods {
		if p.Phase == "Running" && withoutMemLimit(p) && !c.LimitRanges[p.Namespace] {
			counts[p.Namespace]++
		}
	}
	var out []Risk
	for _, ns := range sortedKeys(counts) {
		out = append(out, Risk{
			ID: "NS2", Level: LevelNamespace, Target: ns, Card: CardNoLimitRange, Severity: SeverityInfo,
			Summary:  fmt.Sprintf("no LimitRange, and %d running pod(s) without a memory limit", counts[ns]),
			Evidence: []Evidence{{Query: "limitranges in " + ns, Value: "none"}},
			Action:   "Add a LimitRange with a default memory limit so new pods get one",
		})
	}
	return out
}

// C1: a PodDisruptionBudget that blocks node drains.
func pdbBlocksDrain(c Cluster) []Risk {
	var out []Risk
	for _, b := range c.PDBs {
		if b.ExpectedPods == 0 || b.DisruptionsAllowed > 0 || b.CurrentHealthy < b.ExpectedPods {
			continue
		}
		out = append(out, Risk{
			ID: "C1", Level: LevelCluster, Target: b.Namespace + "/" + b.Name, Card: CardPDBBlocksDrain, Severity: SeverityWarning,
			Summary:  "all pods are healthy yet no disruption is allowed: the next node drain or cluster upgrade will hang",
			Evidence: []Evidence{{Query: "poddisruptionbudget status", Value: fmt.Sprintf("minAvailable %s, maxUnavailable %s, %d of %d healthy, disruptionsAllowed 0", orNone(b.MinAvailable), orNone(b.MaxUnavailable), b.CurrentHealthy, b.ExpectedPods)}},
			Action:   "Allow at least one disruption (maxUnavailable 1) or add a replica",
		})
	}
	return out
}

// C2: if the busiest node goes down, its pods no longer fit on the others.
func nMinusOne(c Cluster) []Risk {
	var nodes []Node
	for _, n := range c.Nodes {
		if !n.Unschedulable {
			nodes = append(nodes, n)
		}
	}
	if len(nodes) < 2 {
		return nil
	}
	requested := map[string]float64{}
	movable := map[string]float64{}
	for _, p := range c.Pods {
		if p.Phase != "Running" {
			continue
		}
		for _, ct := range p.Containers {
			requested[p.Node] += ct.MemRequest
			if p.OwnerKind != "DaemonSet" {
				movable[p.Node] += ct.MemRequest
			}
		}
	}
	busiest := nodes[0]
	for _, n := range nodes[1:] {
		if requested[n.Name] > requested[busiest.Name] {
			busiest = n
		}
	}
	var room float64
	for _, n := range nodes {
		if n.Name != busiest.Name {
			room += n.AllocMem - requested[n.Name]
		}
	}
	need := movable[busiest.Name]
	if need <= room {
		return nil
	}
	return []Risk{{
		ID: "C2", Level: LevelCluster, Target: "busiest node " + busiest.Name, Card: CardNMinusOne, Severity: SeverityWarning,
		Summary:  fmt.Sprintf("if %s goes down, %s of memory requests must move but only %s is free on the other nodes", busiest.Name, sizeText(need), sizeText(room)),
		Evidence: []Evidence{{Query: "pod requests and node allocatable", Value: fmt.Sprintf("%d schedulable nodes", len(nodes))}},
		Action:   "Add a node or lower requests that exceed real use before the next node failure or upgrade",
	}}
}

func sizeText(v float64) string {
	if v >= gib {
		return fmt.Sprintf("%.1f GiB", v/gib)
	}
	return fmt.Sprintf("%.0f MiB", v/mib)
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}
