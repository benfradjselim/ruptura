package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
	"sort"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

const (
	// rangePoints is the number of points asked of each range query.
	rangePoints = 240
	minStep     = time.Minute
	// minLookback is read even when Prometheus reports no depth yet.
	minLookback = time.Hour
)

// Series classes, the key prefixes of the engine's own samples.
const (
	classContainerMem = "cm"
	classNodeMem      = "nm"
	classRequests     = "rq"
	classDisk         = "du"
	classVolume       = "pv"
	classQuota        = "qu"
)

// SampleStore keeps the engine's own samples so deadlines do not depend on
// the Prometheus retention.
type SampleStore interface {
	AppendAuditSample(key string, at time.Time, v float64) error
	AuditSamples(key string, from time.Time) ([]failuremodes.Sample, error)
}

// Collect reads the objects and series of one pass. Errors on one source are
// logged in the returned gaps and do not stop the pass.
func Collect(ctx context.Context, kube *Kube, prom Prom, store SampleStore, d Discovery, now time.Time) (Cluster, []Gap) {
	c := Cluster{Now: now, LimitRanges: map[string]bool{}, Acknowledged: map[string]string{}, Has: d.Has, PromURL: d.PromURL,
		Series: Series{ContainerMem: map[string][]failuremodes.Sample{}, NodeMemBytes: map[string][]failuremodes.Sample{},
			Requests: map[string][]failuremodes.Sample{},
			DiskUsed: map[string][]failuremodes.Sample{}, VolumeUsed: map[string][]failuremodes.Sample{}, QuotaUsed: map[string][]failuremodes.Sample{}}}
	gaps := readObjects(ctx, kube, &c)
	if prom != nil {
		gaps = append(gaps, readSeries(ctx, prom, d, &c)...)
	}
	certs, unread := readCertificates(ctx, kube, prom, d, c.Nodes, now)
	c.Certificates, gaps = certs, append(gaps, unread...)
	quotaFromAPI(&c)
	if store != nil {
		gaps = append(gaps, mergeOwn(store, &c, now)...)
	}
	return c, gaps
}

// readObjects reads every kind of objectPaths, with the acknowledgement each
// object carries.
func readObjects(ctx context.Context, kube *Kube, c *Cluster) []Gap {
	add := objectReaders(c)
	var gaps []Gap
	for _, kind := range sortedKeys(objectPaths) {
		err := kube.List(ctx, objectPaths[kind], func(items []json.RawMessage) error {
			for _, raw := range items {
				if err := add[kind](raw); err != nil {
					return err
				}
				if err := c.readAcknowledgement(kind, raw); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			gaps = append(gaps, Gap{What: kind, Reason: err.Error()})
		}
	}
	return gaps
}

// objectReaders adds one object of each kind to the cluster.
func objectReaders(c *Cluster) map[string]func(json.RawMessage) error {
	// Workloads are read only for their acknowledgement.
	workload := func(json.RawMessage) error { return nil }
	return map[string]func(json.RawMessage) error{
		"nodes":                func(raw json.RawMessage) error { return parseInto(&c.Nodes, raw, parseNode) },
		"pods":                 func(raw json.RawMessage) error { return parseInto(&c.Pods, raw, parsePod) },
		"resourcequotas":       func(raw json.RawMessage) error { return parseInto(&c.Quotas, raw, parseQuota) },
		"poddisruptionbudgets": func(raw json.RawMessage) error { return parseInto(&c.PDBs, raw, parsePDB) },
		"deployments":          workload,
		"statefulsets":         workload,
		"daemonsets":           workload,
		"namespaces": func(raw json.RawMessage) error {
			m, err := parseMeta(raw)
			c.Namespaces = append(c.Namespaces, m.Name)
			return err
		},
		"limitranges": func(raw json.RawMessage) error {
			m, err := parseMeta(raw)
			c.LimitRanges[m.Namespace] = true
			return err
		},
	}
}

func parseInto[T any](list *[]T, raw json.RawMessage, parse func(json.RawMessage) (T, error)) error {
	item, err := parse(raw)
	if err != nil {
		return err
	}
	*list = append(*list, item)
	return nil
}

// lookback is min(Prometheus depth, 15 days), at least one hour.
func lookback(d Discovery) time.Duration {
	l := d.Depth
	if l > lookbackMax {
		l = lookbackMax
	}
	if l < minLookback {
		l = minLookback
	}
	return l
}

func readSeries(ctx context.Context, prom Prom, d Discovery, c *Cluster) []Gap {
	window := lookback(d)
	step := window / rangePoints
	if step < minStep {
		step = minStep
	}
	start := c.Now.Add(-window)
	stepText := fmt.Sprintf("%ds", int(step.Seconds()))
	byIP := nodesByIP(c.Nodes)
	queries := []struct {
		need  string
		query string
		into  map[string][]failuremodes.Sample
		key   func(map[string]string) string
	}{
		{"container_memory_working_set_bytes", `max by (namespace, pod, container) (max_over_time(container_memory_working_set_bytes{container!="",container!="POD"}[` + stepText + `]))`, c.Series.ContainerMem,
			func(l map[string]string) string { return joinLabels(l, "namespace", "pod", "container") }},
		{"container_memory_working_set_bytes", QueryNodeMem, c.Series.NodeMemBytes,
			func(l map[string]string) string { return l["node"] }},
		{"kube_pod_container_resource_requests", QueryRequests, c.Series.Requests,
			func(l map[string]string) string { return joinLabels(l, "node", "resource") }},
		{"node_filesystem_avail_bytes", QueryDiskUsed, c.Series.DiskUsed,
			func(l map[string]string) string {
				if l["mountpoint"] == "" {
					return ""
				}
				return nodeOf(l, byIP) + ":" + l["mountpoint"]
			}},
		{"kubelet_volume_stats_capacity_bytes", QueryVolumeUsed, c.Series.VolumeUsed,
			func(l map[string]string) string { return joinLabels(l, "namespace", "persistentvolumeclaim") }},
		{"kube_resourcequota", QueryQuotaUsed, c.Series.QuotaUsed,
			func(l map[string]string) string { return joinLabels(l, "namespace", "resourcequota", "resource") }},
	}
	var gaps []Gap
	for _, q := range queries {
		if !d.Has[q.need] {
			continue
		}
		result, err := prom.QueryRange(ctx, q.query, start, c.Now, step)
		if err != nil {
			gaps = append(gaps, Gap{What: q.need, Reason: "range query failed: " + err.Error()})
			continue
		}
		for _, s := range onePerDisk(result, byIP) {
			key := q.key(s.Labels)
			samples := toSamples(s.Points)
			if !validKey(key) || len(samples) == 0 {
				continue
			}
			q.into[key] = append(q.into[key], samples...)
		}
	}
	return gaps
}

// mainMount is the mountpoint that names a disk mounted at several places: it
// is the one that fills on a node.
const mainMount = "/var"

// onePerDisk keeps one series per node and device: a disk mounted at several
// places is still one disk. Series without a device are kept as they are.
func onePerDisk(series []sources.RangeSeries, byIP map[string]string) []sources.RangeSeries {
	names := map[string]string{}
	disk := func(l map[string]string) string { return nodeOf(l, byIP) + "|" + l["device"] }
	for _, s := range series {
		mount := s.Labels["mountpoint"]
		if known, seen := names[disk(s.Labels)]; !seen || mount == mainMount || (known != mainMount && mount < known) {
			names[disk(s.Labels)] = mount
		}
	}
	var out []sources.RangeSeries
	for _, s := range series {
		if s.Labels["device"] == "" || s.Labels["mountpoint"] == names[disk(s.Labels)] {
			out = append(out, s)
		}
	}
	return out
}

// nodeOf names the node of a node-exporter series: its node label when the
// scrape config sets one, else the node whose address is the instance host.
func nodeOf(l map[string]string, byIP map[string]string) string {
	for _, k := range []string{"node", "nodename"} {
		if l[k] != "" {
			return l[k]
		}
	}
	host := l["instance"]
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if name := byIP[host]; name != "" {
		return name
	}
	return host
}

func nodesByIP(nodes []Node) map[string]string {
	out := map[string]string{}
	for _, n := range nodes {
		for _, a := range n.Addresses {
			out[a] = n.Name
		}
	}
	return out
}

// joinLabels joins label values with "/", or returns "" when one is missing.
func joinLabels(l map[string]string, names ...string) string {
	parts := make([]string, len(names))
	for i, n := range names {
		if l[n] == "" {
			return ""
		}
		parts[i] = l[n]
	}
	return strings.Join(parts, "/")
}

func validKey(key string) bool { return key != "" && key[0] != ':' }

func toSamples(points []sources.Point) []failuremodes.Sample {
	out := make([]failuremodes.Sample, 0, len(points))
	for _, p := range points {
		if math.IsNaN(p.V) || math.IsInf(p.V, 0) {
			continue
		}
		sec, frac := math.Modf(p.T)
		out = append(out, failuremodes.Sample{At: time.Unix(int64(sec), int64(frac*1e9)), Ratio: p.V})
	}
	return out
}

// quotaFromAPI adds the current quota status as a sample when kube-state-metrics
// does not export quotas, so NS1 still builds its own history.
func quotaFromAPI(c *Cluster) {
	for _, q := range c.Quotas {
		for res, hard := range q.Hard {
			key := q.Namespace + "/" + q.Name + "/" + res
			if hard <= 0 || len(c.Series.QuotaUsed[key]) > 0 {
				continue
			}
			c.Series.QuotaUsed[key] = []failuremodes.Sample{{At: c.Now, Ratio: q.Used[res] / hard}}
		}
	}
}

// mergeOwn saves the newest value of every series as the engine's own sample,
// then prepends the own samples older than what Prometheus returned.
func mergeOwn(store SampleStore, c *Cluster, now time.Time) []Gap {
	classes := []struct {
		class string
		m     map[string][]failuremodes.Sample
	}{
		{classContainerMem, c.Series.ContainerMem},
		{classNodeMem, c.Series.NodeMemBytes},
		{classRequests, c.Series.Requests},
		{classDisk, c.Series.DiskUsed},
		{classVolume, c.Series.VolumeUsed},
		{classQuota, c.Series.QuotaUsed},
	}
	failed := 0
	for _, cl := range classes {
		for key, series := range cl.m {
			if len(series) == 0 {
				delete(cl.m, key)
				continue
			}
			sortSamples(series)
			own, err := store.AuditSamples(cl.class+"|"+key, now.Add(-lookbackMax))
			if err != nil {
				failed++
				continue
			}
			if latest := series[len(series)-1]; store.AppendAuditSample(cl.class+"|"+key, latest.At, latest.Ratio) != nil {
				failed++
			}
			cl.m[key] = merge(own, series)
		}
	}
	if failed > 0 {
		return []Gap{{What: "own samples", Reason: fmt.Sprintf("%d series could not be read or saved in engine storage", failed)}}
	}
	return nil
}

// merge keeps the own samples older than the first Prometheus sample.
func merge(own, prom []failuremodes.Sample) []failuremodes.Sample {
	if len(prom) == 0 {
		return own
	}
	first := prom[0].At
	out := make([]failuremodes.Sample, 0, len(own)+len(prom))
	for _, s := range own {
		if s.At.Before(first) {
			out = append(out, s)
		}
	}
	sortSamples(out)
	return append(out, prom...)
}

func sortSamples(s []failuremodes.Sample) {
	sort.Slice(s, func(i, j int) bool { return s[i].At.Before(s[j].At) })
}
