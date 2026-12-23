package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

var now = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

// fakeAPI serves list fixtures and records RupturaReport writes.
type fakeAPI struct {
	mu        sync.Mutex
	lists     map[string]string
	objects   map[string]string
	forbidden map[string]bool
	reports   map[string]map[string]any
	created   int
}

func newFakeAPI() *fakeAPI {
	return &fakeAPI{reports: map[string]map[string]any{}, forbidden: map[string]bool{}, lists: map[string]string{
		"/api/v1/nodes": `[{"metadata":{"name":"n1"},"status":{"allocatable":{"memory":"8Gi","cpu":"4"}}},
		                   {"metadata":{"name":"n2"},"status":{"allocatable":{"memory":"8Gi","cpu":"4"}}}]`,
		"/api/v1/pods": `[{"metadata":{"name":"api-7d9f-x","namespace":"shop","ownerReferences":[{"kind":"ReplicaSet","name":"api-7d9f"}]},
		                   "spec":{"nodeName":"n1","containers":[{"name":"app","resources":{"requests":{"memory":"256Mi"}}}]},
		                   "status":{"phase":"Running","qosClass":"Burstable","containerStatuses":[{"name":"app","restartCount":0,"state":{}}]}},
		                  {"metadata":{"name":"db-0","namespace":"shop","ownerReferences":[{"kind":"StatefulSet","name":"db"}]},
		                   "spec":{"nodeName":"n2","containers":[{"name":"db","resources":{"limits":{"memory":"1Gi"},"requests":{"memory":"1Gi"}}}]},
		                   "status":{"phase":"Running","qosClass":"Guaranteed","containerStatuses":[{"name":"db","restartCount":5,"state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastState":{"terminated":{"reason":"OOMKilled","finishedAt":"2026-12-16T11:00:00Z"}}}]}}]`,
		"/api/v1/namespaces":         `[{"metadata":{"name":"shop"}},{"metadata":{"name":"default"}}]`,
		"/api/v1/resourcequotas":     `[{"metadata":{"name":"compute","namespace":"shop"},"status":{"hard":{"pods":"10"},"used":{"pods":"7"}}}]`,
		"/api/v1/limitranges":        `[]`,
		"/apis/apps/v1/deployments":  `[]`,
		"/apis/apps/v1/statefulsets": `[]`,
		"/apis/apps/v1/daemonsets":   `[]`,
		"/apis/policy/v1/poddisruptionbudgets": `[{"metadata":{"name":"db","namespace":"shop"},"spec":{"maxUnavailable":0},
		                   "status":{"expectedPods":1,"currentHealthy":1,"disruptionsAllowed":0}}]`,
		"/api/v1/services": `[{"metadata":{"name":"prometheus-operated","namespace":"monitoring"},"spec":{"ports":[{"name":"web","port":9090}]}},
		                      {"metadata":{"name":"grafana","namespace":"monitoring"},"spec":{"ports":[{"port":80}]}}]`,
	}}
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.forbidden[r.URL.Path] || f.forbidden[r.Method+" "+r.URL.Path] {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	switch {
	case r.URL.Path == "/version":
		fmt.Fprint(w, `{"gitVersion":"v1.31.0"}`)
	case strings.HasPrefix(r.URL.Path, "/apis/ruptura.io/"):
		f.reportsAPI(w, r)
	case f.objects[r.URL.Path] != "":
		fmt.Fprint(w, f.objects[r.URL.Path])
	case f.lists[r.URL.Path] != "":
		fmt.Fprintf(w, `{"metadata":{},"items":%s}`, f.lists[r.URL.Path])
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeAPI) reportsAPI(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/apis/ruptura.io/v1alpha1/namespaces/ruptura/rupturareports"), "/")
	name := ""
	if len(parts) > 1 {
		name = parts[1]
	}
	switch r.Method {
	case http.MethodPost:
		var obj map[string]any
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &obj)
		md := obj["metadata"].(map[string]any)
		if f.reports[md["name"].(string)] != nil {
			http.Error(w, "already exists", http.StatusConflict)
			return
		}
		f.created++
		md["creationTimestamp"] = fmt.Sprintf("2026-12-16T00:%02d:00Z", f.created)
		f.reports[md["name"].(string)] = obj
		_ = json.NewEncoder(w).Encode(obj)
	case http.MethodPut:
		var obj map[string]any
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &obj)
		f.reports[name] = obj
		_ = json.NewEncoder(w).Encode(obj)
	case http.MethodDelete:
		delete(f.reports, name)
	case http.MethodGet:
		if name != "" {
			if f.reports[name] == nil {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(f.reports[name])
			return
		}
		var items []map[string]any
		for _, obj := range f.reports {
			items = append(items, obj)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
	}
}

// fakeProm answers the discovery and range queries of the audit.
type fakeProm struct {
	depth  float64
	series map[string][]sources.RangeSeries
}

func (p *fakeProm) QueryVector(_ context.Context, q string) ([]sources.Series, error) {
	if strings.HasPrefix(q, "time()") {
		return []sources.Series{{Value: p.depth}}, nil
	}
	if strings.Contains(q, "kube_resourcequota") {
		return nil, nil
	}
	return []sources.Series{{Value: 3}}, nil
}

func (p *fakeProm) QueryRange(_ context.Context, q string, _, _ time.Time, _ time.Duration) ([]sources.RangeSeries, error) {
	for k, v := range p.series {
		if strings.Contains(q, k) {
			return v, nil
		}
	}
	return nil, nil
}

func (p *fakeProm) GetJSON(_ context.Context, path string, out any) error {
	return json.Unmarshal([]byte(`{"storage.tsdb.retention.time":"2h"}`), out)
}

func TestDiscoverAndFindPrometheus(t *testing.T) {
	api := newFakeAPI()
	api.lists["/apis/route.openshift.io"] = "[]"
	api.forbidden["/apis/policy/v1/poddisruptionbudgets"] = true
	srv := httptest.NewServer(api)
	defer srv.Close()
	kube := NewKube(srv.URL, "t", srv.Client())

	d := Discover(context.Background(), kube, &fakeProm{depth: 7200}, "http://prom", now)

	if d.Platform != "openshift" || d.Version != "v1.31.0" || d.Nodes != 2 || d.Retention != "2h" || d.Depth != 2*time.Hour {
		t.Fatalf("discovery = %+v", d)
	}
	var gaps []string
	for _, g := range d.Gaps {
		gaps = append(gaps, g.What)
	}
	if got := strings.Join(gaps, ","); got != "poddisruptionbudgets,kube_resourcequota" {
		t.Fatalf("gaps = %s", got)
	}
	url := FindPrometheus(context.Background(), kube, func(u string) bool { return true })
	if url != "http://prometheus-operated.monitoring.svc:9090" {
		t.Fatalf("url = %s", url)
	}
	if got := FindPrometheus(context.Background(), kube, func(string) bool { return false }); got != "" {
		t.Fatalf("no probe accepted, got %s", got)
	}
}

func TestDiscoverWithoutPrometheus(t *testing.T) {
	srv := httptest.NewServer(newFakeAPI())
	defer srv.Close()

	d := Discover(context.Background(), NewKube(srv.URL, "", srv.Client()), nil, "", now)

	if d.Platform != "kubernetes" || len(d.Gaps) != 1 || d.Gaps[0].What != "metrics" {
		t.Fatalf("discovery = %+v", d)
	}
}

func TestQuantityAndWorkloadName(t *testing.T) {
	tests := map[string]float64{"512Mi": 512 * mib, "1Gi": gib, "100m": 0.1, "2": 2, "1e3": 1000, "1.5G": 1.5e9, "": 0, "bad": 0, "xMi": 0}
	for in, want := range tests {
		if got := quantity(in); got != want {
			t.Errorf("quantity(%q) = %v, want %v", in, got, want)
		}
	}
}

// stepProm holds up samples from first on: its coarse answer is rounded to the
// hour step of the subquery, and empty while no hour step falls inside the
// data, as Prometheus answers; its range answer is exact.
type stepProm struct {
	fakeProm
	first, now time.Time
}

func (p *stepProm) QueryVector(_ context.Context, q string) ([]sources.Series, error) {
	coarse := p.first.Truncate(time.Hour)
	if coarse.Before(p.first) {
		coarse = coarse.Add(time.Hour)
	}
	if coarse.After(p.now) {
		return nil, nil
	}
	return []sources.Series{{Value: p.now.Sub(coarse).Seconds()}}, nil
}

func (p *stepProm) QueryRange(_ context.Context, _ string, start, end time.Time, step time.Duration) ([]sources.RangeSeries, error) {
	var points []sources.Point
	for t := start; !t.After(end); t = t.Add(step) {
		if !t.Before(p.first) {
			points = append(points, sources.Point{T: float64(t.Unix()), V: float64(p.first.Unix())})
		}
	}
	return []sources.RangeSeries{{Points: points}}, nil
}

func TestDepthIsExactNotRoundedToTheHour(t *testing.T) {
	first := now.Add(-3*time.Hour - 40*time.Minute)
	got := depth(context.Background(), &stepProm{first: first, now: now}, now)
	if got != 3*time.Hour+40*time.Minute {
		t.Fatalf("depth = %s, want 3h40m0s", got)
	}
}

func TestDepthBeforeTheFirstWholeHour(t *testing.T) {
	young := now.Add(50 * time.Minute)
	first := now.Add(20 * time.Minute)
	got := depth(context.Background(), &stepProm{first: first, now: young}, young)
	if got != 30*time.Minute {
		t.Fatalf("depth = %s, want 30m0s", got)
	}
}

// discoverWith runs a discovery without Prometheus against the API.
func discoverWith(t *testing.T, api *fakeAPI) Discovery {
	t.Helper()
	srv := httptest.NewServer(api)
	defer srv.Close()
	return Discover(context.Background(), NewKube(srv.URL, "", srv.Client()), nil, "", now)
}
