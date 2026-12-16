package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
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
	classDisk         = "du"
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
	c := Cluster{Now: now, LimitRanges: map[string]bool{}, Has: d.Has, PromURL: d.PromURL,
		Series: Series{ContainerMem: map[string][]failuremodes.Sample{}, NodeMemBytes: map[string][]failuremodes.Sample{},
			DiskUsed: map[string][]failuremodes.Sample{}, QuotaUsed: map[string][]failuremodes.Sample{}}}
	gaps := readObjects(ctx, kube, &c)
	if prom != nil {
		gaps = append(gaps, readSeries(ctx, prom, d, &c)...)
	}
	quotaFromAPI(&c)
	if store != nil {
		gaps = append(gaps, mergeOwn(store, &c, now)...)
	}
	return c, gaps
}

func readObjects(ctx context.Context, kube *Kube, c *Cluster) []Gap {
	var gaps []Gap
	read := func(kind string, each func(json.RawMessage) error) {
		err := kube.List(ctx, objectPaths[kind], func(items []json.RawMessage) error {
			for _, raw := range items {
				if err := each(raw); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			gaps = append(gaps, Gap{What: kind, Reason: err.Error()})
		}
	}
	read("nodes", func(raw json.RawMessage) error {
		n, err := parseNode(raw)
		c.Nodes = append(c.Nodes, n)
		return err
	})
	read("pods", func(raw json.RawMessage) error {
		p, err := parsePod(raw)
		c.Pods = append(c.Pods, p)
		return err
	})
	read("namespaces", func(raw json.RawMessage) error {
		m, err := parseMeta(raw)
		c.Namespaces = append(c.Namespaces, m.Name)
		return err
	})
	read("limitranges", func(raw json.RawMessage) error {
		m, err := parseMeta(raw)
		c.LimitRanges[m.Namespace] = true
		return err
	})
	read("resourcequotas", func(raw json.RawMessage) error {
		q, err := parseQuota(raw)
		c.Quotas = append(c.Quotas, q)
		return err
	})
	read("poddisruptionbudgets", func(raw json.RawMessage) error {
		b, err := parsePDB(raw)
		c.PDBs = append(c.PDBs, b)
		return err
	})
	return gaps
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
	queries := []struct {
		need  string
		query string
		into  map[string][]failuremodes.Sample
		key   func(map[string]string) string
	}{
		{"container_memory_working_set_bytes", `max by (namespace, pod, container) (max_over_time(container_memory_working_set_bytes{container!="",container!="POD"}[` + stepText + `]))`, c.Series.ContainerMem,
			func(l map[string]string) string { return l["namespace"] + "/" + l["pod"] + "/" + l["container"] }},
		{"container_memory_working_set_bytes", QueryNodeMem, c.Series.NodeMemBytes,
			func(l map[string]string) string { return l["node"] }},
		{"node_filesystem_avail_bytes", QueryDiskUsed, c.Series.DiskUsed,
			func(l map[string]string) string { return nodeOf(l) + ":" + l["mountpoint"] }},
		{"kube_resourcequota", QueryQuotaUsed, c.Series.QuotaUsed,
			func(l map[string]string) string {
				return l["namespace"] + "/" + l["resourcequota"] + "/" + l["resource"]
			}},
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
		for _, s := range result {
			key := q.key(s.Labels)
			if key == "" || key[0] == ':' || key[len(key)-1] == '/' {
				continue
			}
			q.into[key] = append(q.into[key], toSamples(s.Points)...)
		}
	}
	return gaps
}

func nodeOf(l map[string]string) string {
	for _, k := range []string{"node", "nodename", "instance"} {
		if l[k] != "" {
			return l[k]
		}
	}
	return ""
}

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
		{classDisk, c.Series.DiskUsed},
		{classQuota, c.Series.QuotaUsed},
	}
	failed := 0
	for _, cl := range classes {
		for key, series := range cl.m {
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
