package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

// DiscoverTimeout bounds discovery at start.
const DiscoverTimeout = 5 * time.Minute

// lookbackMax is the longest history the audit reads from Prometheus.
const lookbackMax = 15 * 24 * time.Hour

// seriesQuota is the use of every ResourceQuota, absent on a cluster without one.
const seriesQuota = "kube_resourcequota"

// RequiredSeries lists the series the minimal profile reads, and the risks
// that need each one.
var RequiredSeries = []struct {
	Name  string
	Risks string
}{
	{"container_memory_working_set_bytes", "memory risks"},
	{"kube_pod_container_resource_limits", "memory limits"},
	{"node_filesystem_avail_bytes", "disk risks"},
	{"node_filesystem_size_bytes", "disk risks"},
	{seriesQuota, "quota risks"},
	{seriesRestarts, "incident history"},
}

// missingSeries says what could not be checked because a series is absent.
func missingSeries(risks string) string { return "series absent: " + risks + " not evaluated" }

// Prom is the Prometheus API the audit reads.
type Prom interface {
	QueryRange(ctx context.Context, q string, start, end time.Time, step time.Duration) ([]sources.RangeSeries, error)
	QueryVector(ctx context.Context, q string) ([]sources.Series, error)
	GetJSON(ctx context.Context, path string, out any) error
}

// Discovery is what the audit found at start.
type Discovery struct {
	Platform string
	Version  string
	// Cluster is the name of an OpenShift cluster, empty elsewhere.
	Cluster   string
	Nodes     int
	PromURL   string
	Retention string
	// Depth is how far back Prometheus really holds samples, capped at 15 days.
	Depth time.Duration
	Has   map[string]bool
	Seen  []string
	Gaps  []Gap
}

// clusterOf is the domain of an OpenShift cluster, else its infrastructure
// name. Without the right to read it, the report names the platform instead.
func clusterOf(ctx context.Context, kube *Kube) string {
	var infra struct {
		Status struct {
			APIServerURL       string `json:"apiServerURL"`
			InfrastructureName string `json:"infrastructureName"`
		} `json:"status"`
	}
	if err := kube.Get(ctx, "/apis/config.openshift.io/v1/infrastructures/cluster", &infra); err != nil {
		return ""
	}
	if u, err := url.Parse(infra.Status.APIServerURL); err == nil && u.Hostname() != "" {
		return strings.TrimPrefix(u.Hostname(), "api.")
	}
	return infra.Status.InfrastructureName
}

// Discover reads the platform, the Prometheus retention and series, and which
// objects the audit may read.
func Discover(ctx context.Context, kube *Kube, prom Prom, promURL string, now time.Time) Discovery {
	d := Discovery{Platform: "kubernetes", PromURL: promURL, Has: map[string]bool{}}
	var version struct {
		GitVersion string `json:"gitVersion"`
	}
	if err := kube.Get(ctx, "/version", &version); err == nil {
		d.Version = version.GitVersion
	}
	if err := kube.Get(ctx, "/apis/route.openshift.io", &json.RawMessage{}); err == nil {
		d.Platform = "openshift"
		d.Cluster = clusterOf(ctx, kube)
	}
	for _, kind := range sortedKeys(objectPaths) {
		var err error
		if kind == "nodes" {
			err = kube.List(ctx, objectPaths[kind], func(items []json.RawMessage) error {
				d.Nodes += len(items)
				return nil
			})
		} else {
			// One item is enough to know the kind is readable.
			err = kube.Get(ctx, objectPaths[kind]+"?limit=1", &json.RawMessage{})
		}
		switch {
		case err == nil:
			d.Seen = append(d.Seen, kind)
		case errors.Is(err, ErrForbidden):
			d.Gaps = append(d.Gaps, Gap{What: kind, Reason: "not readable: missing get/list in the reader ClusterRole"})
		default:
			d.Gaps = append(d.Gaps, Gap{What: kind, Reason: "API error: " + err.Error()})
		}
	}
	if prom == nil {
		d.Gaps = append(d.Gaps, Gap{What: "metrics", Reason: "no Prometheus found: set spec.input.prometheus.url; deadline risks are off"})
		return d
	}
	d.Retention = retention(ctx, prom)
	d.Depth = depth(ctx, prom, now)
	for _, s := range RequiredSeries {
		got, err := prom.QueryVector(ctx, "count("+s.Name+")")
		if err == nil && len(got) > 0 && got[0].Value > 0 {
			d.Has[s.Name] = true
			d.Seen = append(d.Seen, s.Name)
			continue
		}
		d.Gaps = append(d.Gaps, Gap{What: s.Name, Reason: missingSeries(s.Risks)})
	}
	sort.Strings(d.Seen)
	return d
}

// after is the discovery corrected by what a later pass could read: rights may
// be given or removed, nodes and quotas added, while the engine runs. Without a
// quota, the absence of its series hides nothing.
func (d Discovery) after(pass []Gap, cluster Cluster) Discovery {
	failed := map[string]bool{}
	for _, g := range pass {
		failed[g.What] = true
	}
	read := func(what string) bool { return objectPaths[what] != "" && !failed[what] }
	out := d
	out.Seen, out.Gaps = nil, nil
	for _, what := range d.Seen {
		if !failed[what] && !read(what) {
			out.Seen = append(out.Seen, what)
		}
	}
	for _, kind := range sortedKeys(objectPaths) {
		if read(kind) {
			out.Seen = append(out.Seen, kind)
		}
	}
	sort.Strings(out.Seen)
	noQuota := read("resourcequotas") && len(cluster.Quotas) == 0
	for _, g := range d.Gaps {
		if !read(g.What) && !(noQuota && g.What == seriesQuota) {
			out.Gaps = append(out.Gaps, g)
		}
	}
	if read("nodes") {
		out.Nodes = len(cluster.Nodes)
	}
	return out
}

// retention reads the configured retention; a Thanos querier has no flags.
func retention(ctx context.Context, prom Prom) string {
	var flags map[string]string
	if err := prom.GetJSON(ctx, "/api/v1/status/flags", &flags); err != nil {
		return "unknown"
	}
	if r := flags["storage.tsdb.retention.time"]; r != "" && r != "0s" {
		return r
	}
	return "default (15d)"
}

// depthStep is the resolution of the second depth query.
const depthStep = 30 * time.Second

// depth finds the oldest sample of up within the lookback: the real history
// the audit can read, whatever the retention says. The 15-day subquery steps
// by the hour, so its answer is up to one hour short; a range query over that
// last hour then finds the oldest sample within depthStep. A Prometheus younger
// than the last whole hour has no step inside its data and the subquery returns
// nothing: the range query over the last hour alone then gives the depth.
func depth(ctx context.Context, prom Prom, now time.Time) time.Duration {
	return depthOf(ctx, prom, "up", now)
}

// depthOf is depth for the samples of one metric.
func depthOf(ctx context.Context, prom Prom, metric string, now time.Time) time.Duration {
	var d time.Duration
	got, err := prom.QueryVector(ctx, "time() - min(min_over_time(timestamp("+metric+")[15d:1h]))")
	if err == nil && len(got) > 0 && got[0].Value > 0 {
		d = time.Duration(got[0].Value * float64(time.Second))
	}
	if oldest, ok := oldestSample(ctx, prom, metric, now.Add(-d)); ok && now.Sub(oldest) > d {
		d = now.Sub(oldest)
	}
	if d > lookbackMax {
		d = lookbackMax
	}
	return d.Round(time.Second)
}

// oldestSample returns the oldest sample of a metric in the hour before coarse.
func oldestSample(ctx context.Context, prom Prom, metric string, coarse time.Time) (time.Time, bool) {
	series, err := prom.QueryRange(ctx, "min(timestamp("+metric+"))", coarse.Add(-time.Hour-depthStep), coarse, depthStep)
	if err != nil {
		return time.Time{}, false
	}
	var oldest float64
	for _, s := range series {
		for _, p := range s.Points {
			if p.V > 0 && (oldest == 0 || p.V < oldest) {
				oldest = p.V
			}
		}
	}
	if oldest == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, int64(oldest*float64(time.Second))), true
}

// Prometheus service names tried on vanilla Kubernetes, most specific first.
var promServiceNames = []string{"prometheus-operated", "kube-prometheus-stack-prometheus", "prometheus-k8s", "prometheus-server", "prometheus"}

// FindPrometheus looks for a Prometheus service on vanilla Kubernetes and
// returns the first URL that probe accepts.
func FindPrometheus(ctx context.Context, kube *Kube, probe func(url string) bool) string {
	type candidate struct {
		rank int
		url  string
	}
	var found []candidate
	err := kube.List(ctx, "/api/v1/services", func(items []json.RawMessage) error {
		for _, raw := range items {
			var svc struct {
				Metadata struct {
					Name      string            `json:"name"`
					Namespace string            `json:"namespace"`
					Labels    map[string]string `json:"labels"`
				} `json:"metadata"`
				Spec struct {
					Ports []struct {
						Name string `json:"name"`
						Port int    `json:"port"`
					} `json:"ports"`
				} `json:"spec"`
			}
			if json.Unmarshal(raw, &svc) != nil {
				continue
			}
			rank := serviceRank(svc.Metadata.Name, svc.Metadata.Labels)
			if rank < 0 {
				continue
			}
			port := 9090
			for _, p := range svc.Spec.Ports {
				if p.Name == "web" || p.Name == "http" || p.Name == "http-web" {
					port = p.Port
					break
				}
			}
			found = append(found, candidate{rank, fmt.Sprintf("http://%s.%s.svc:%d", svc.Metadata.Name, svc.Metadata.Namespace, port)})
		}
		return nil
	})
	if err != nil {
		return ""
	}
	sort.SliceStable(found, func(i, j int) bool { return found[i].rank < found[j].rank })
	for _, c := range found {
		if probe(c.url) {
			return c.url
		}
	}
	return ""
}

func serviceRank(name string, labels map[string]string) int {
	for i, n := range promServiceNames {
		if name == n {
			return i
		}
	}
	if strings.Contains(labels["app.kubernetes.io/name"], "prometheus") && !strings.Contains(name, "operator") && !strings.Contains(name, "alertmanager") {
		return len(promServiceNames)
	}
	return -1
}
