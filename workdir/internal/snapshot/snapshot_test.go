package snapshot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/eventlog"
	"github.com/benfradjselim/ruptura/internal/logburst"
	"github.com/benfradjselim/ruptura/internal/sources"
)

var at = time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC)

// fakeProm answers every range query with one series, and kube_pod_info with
// the node of the workload's pod; it records the queries.
type fakeProm struct{ ranges []string }

func (f *fakeProm) QueryRange(_ context.Context, q string, start, end time.Time, step time.Duration) ([]sources.RangeSeries, error) {
	f.ranges = append(f.ranges, q)
	n := int(end.Sub(start) / step)
	points := make([]sources.Point, 0, n)
	for i := 0; i < n; i++ {
		points = append(points, sources.Point{T: float64(start.Add(time.Duration(i) * step).Unix()), V: 1})
	}
	return []sources.RangeSeries{{Labels: map[string]string{"q": "x"}, Points: points}}, nil
}

func (f *fakeProm) QueryVector(_ context.Context, q string) ([]sources.Series, error) {
	if strings.Contains(q, "kube_pod_info") {
		return []sources.Series{{Labels: map[string]string{"node": "worker-1"}, Value: 1}}, nil
	}
	return nil, nil
}

type fakeEvents struct{}

func (fakeEvents) ListEvents(_ context.Context, ns, sel string) ([]discovery.Event, error) {
	if ns == "shop" {
		return []discovery.Event{
			{Kind: "Pod", Namespace: "shop", Name: "api-7d9f-x1", Reason: "BackOff", Last: at.Add(-time.Minute)},
			{Kind: "Pod", Namespace: "shop", Name: "cart-1", Reason: "BackOff", Last: at.Add(-time.Minute)},
			{Kind: "Pod", Namespace: "shop", Name: "api-7d9f-x1", Reason: "Pulled", Last: at.Add(-8 * 24 * time.Hour)},
		}, nil
	}
	if strings.Contains(sel, "worker-1") {
		return []discovery.Event{{Kind: "Node", Name: "worker-1", Reason: "NodeHasDiskPressure", Last: at.Add(-time.Hour)}}, nil
	}
	return nil, nil
}

// The wiring test: a workload alert with known sources gives the known
// families, each with a status, and the data narrowed to the workload.
func TestBuildWorkloadAlert(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	logs := logburst.New()
	logs.Add("shop/Deployment/api", at.Add(-2*time.Minute))
	prom := &fakeProm{}
	src := Sources{Prometheus: prom, Events: fakeEvents{}, Logs: logs, Catalog: catalog, Depth: "standard",
		Changes: func(time.Time) []discovery.Change {
			return []discovery.Change{{Workload: "shop/Deployment/api", Image: "api:2", At: at.Add(-time.Hour)}, {Workload: "shop/Deployment/cart", At: at}}
		},
		Services: func(string) []string { return nil }}
	snap := Build(context.Background(), src, Request{Trigger: "alert", Mode: "saturation", Level: "workload", Target: "shop/Deployment/api", Workload: "shop/Deployment/api", At: at}, "s1")

	for _, f := range []string{FamilyMetrics, FamilyEvents, FamilyChanges, FamilyLogs, FamilyTraces, FamilyDeep} {
		if snap.Families[f].Status == "" {
			t.Fatalf("family %s has no status", f)
		}
	}
	if snap.Object != (Object{Kind: "Deployment", Namespace: "shop", Name: "api"}) || len(snap.Nodes) != 1 || snap.Nodes[0] != "worker-1" {
		t.Fatalf("object %+v nodes %v", snap.Object, snap.Nodes)
	}
	metrics := snap.Families[FamilyMetrics]
	queries := metrics.Data.([]Query)
	if metrics.Status != StatusPresent || len(queries) == 0 {
		t.Fatalf("metrics = %s, %d queries", metrics.Status, len(queries))
	}
	ofNode, ofPods := 0, 0
	for _, q := range queries {
		if len(q.Windows) != 3 || len(q.Windows[0].Series[0].Points) != 120 || len(q.Windows[1].Series[0].Points) != 288 || len(q.Windows[2].Series[0].Points) != 168 {
			t.Fatalf("query %s windows = %+v", q.Name, q.Windows)
		}
		if q.Of == "node" {
			ofNode++
		}
		if strings.HasSuffix(q.Name, "(pods)") {
			ofPods++
		}
	}
	if ofNode == 0 || ofPods == 0 {
		t.Fatalf("node queries %d, pod queries %d: want both", ofNode, ofPods)
	}
	for _, q := range prom.ranges {
		if !strings.Contains(q, ") and on(") {
			t.Fatalf("unrestricted query: %s", q)
		}
	}
	events := snap.Families[FamilyEvents].Data.([]discovery.Event)
	if len(events) != 2 || events[0].Reason != "NodeHasDiskPressure" || events[1].Name != "api-7d9f-x1" {
		t.Fatalf("events = %+v, want the node event and the workload's pod event only", events)
	}
	if ch := snap.Families[FamilyChanges].Data.([]discovery.Change); len(ch) != 1 || ch[0].Image != "api:2" {
		t.Fatalf("changes = %+v", ch)
	}
	logsData := snap.Families[FamilyLogs].Data.(LogCounters)
	if snap.Families[FamilyLogs].Status != StatusPartial || len(logsData.ErrorsPerMinute) != 60 || logsData.Templates.Status != StatusAbsent {
		t.Fatalf("logs = %+v", snap.Families[FamilyLogs])
	}
	if snap.Families[FamilyTraces].Status != StatusAbsent || snap.Families[FamilyDeep].Status != StatusAbsent {
		t.Fatalf("traces %+v deep %+v", snap.Families[FamilyTraces], snap.Families[FamilyDeep])
	}
}

func TestBuildWithoutSourcesMarksEveryFamilyAbsent(t *testing.T) {
	snap := Build(context.Background(), Sources{}, Request{Level: "pod", Target: "shop/api-1/api", Workload: "shop/Deployment/api", At: at}, "s2")
	if len(snap.Families) != 6 {
		t.Fatalf("families = %d, want all 6", len(snap.Families))
	}
	for name, f := range snap.Families {
		if f.Status != StatusAbsent || f.Reason == "" {
			t.Fatalf("family %s = %+v, want absent with a reason", name, f)
		}
	}
	if snap.Object.Kind != "Pod" || snap.Owner == nil || snap.Owner.Name != "api" {
		t.Fatalf("object %+v owner %+v", snap.Object, snap.Owner)
	}
}

func TestRestrict(t *testing.T) {
	q, ok := restrict("up", map[string]string{"pod": "api-1", "namespace": "shop"})
	want := `(up) and on(namespace,pod) label_replace(label_replace(vector(1), "namespace", "shop", "", ""), "pod", "api-1", "", "")`
	if !ok || q != want {
		t.Fatalf("restrict = %s", q)
	}
	if _, ok := restrict("up", map[string]string{"pod": `a"b`}); ok {
		t.Fatal("accepted a quote in a label value")
	}
	if q, _ := podsOf("x", "shop", "Deployment", "web.v2"); !strings.Contains(q, `created_by_name=~"web\\.v2-[a-z0-9]+"`) {
		t.Fatalf("podsOf = %s", q)
	}
}

func TestTracesFamilyQueriesTheWorkloadService(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	prom := &fakeProm{}
	src := Sources{Prometheus: prom, Catalog: catalog, Services: func(w string) []string {
		if w == "trace-demo/Deployment/payments" {
			return []string{"payments"}
		}
		return nil
	}}
	snap := Build(context.Background(), src, Request{Level: "workload", Target: "trace-demo/Deployment/payments", At: at}, "s3")
	traces := snap.Families[FamilyTraces]
	if traces.Status != StatusPresent || len(traces.Data.([]Query)) != 6 {
		t.Fatalf("traces = %s, want 6 queries present (calls, failed, p95, in and out)", traces.Status)
	}
	found := false
	for _, q := range prom.ranges {
		if strings.Contains(q, `server="payments",server_k8s_namespace_name=~"trace-demo|"`) {
			found = true
		}
	}
	if !found {
		t.Fatal("no service graph query narrowed to the workload's namespace")
	}
}

type memParts struct {
	parts map[string]NodePart
	puts  int
}

func (m *memParts) GetNodePart(node string, slot time.Time) (NodePart, bool, error) {
	p, ok := m.parts[node+slot.String()]
	return p, ok, nil
}

func (m *memParts) PutNodePart(p NodePart) error {
	m.parts[p.Node+p.Slot.String()] = p
	m.puts++
	return nil
}

func (m *memParts) list() []NodePart {
	out := make([]NodePart, 0, len(m.parts))
	for _, p := range m.parts {
		out = append(out, p)
	}
	return out
}

// The identity test of shared node metrics: a snapshot stripped of its node
// metrics and rebuilt from the stored node part is byte for byte the snapshot
// taken whole; and taken whole with sharing it equals the one taken without.
func TestSharedNodeMetricsRebuildIdentical(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	parts := &memParts{parts: map[string]NodePart{}}
	shared := Sources{Prometheus: &fakeProm{}, Catalog: catalog, NodeParts: parts}
	plain := Sources{Prometheus: &fakeProm{}, Catalog: catalog}
	req := Request{Level: "workload", Target: "shop/Deployment/api", At: at}

	full := Build(context.Background(), shared, req, "s1")
	whole := Build(context.Background(), plain, req, "s1")
	if len(full.NodeRefs) != 1 || full.NodeRefs[0].Node != "worker-1" {
		t.Fatalf("node refs = %+v", full.NodeRefs)
	}
	stripped := Strip(full)
	if n := len(stripped.Families[FamilyMetrics].Data.([]Query)); n >= len(full.Families[FamilyMetrics].Data.([]Query)) {
		t.Fatalf("stripped kept %d queries, want fewer than the full snapshot", n)
	}
	rebuilt := Rebuild(stripped, parts.list())
	a, _ := json.Marshal(full)
	b, _ := json.Marshal(rebuilt)
	if string(a) != string(b) {
		t.Fatal("rebuilt snapshot differs from the snapshot taken whole")
	}
	full.NodeRefs = nil // the only field sharing adds
	c, _ := json.Marshal(whole)
	d, _ := json.Marshal(full)
	if string(c) != string(d) {
		t.Fatal("a snapshot taken with sharing differs from one taken without")
	}

	// A second snapshot in the same slot reuses the part: no new node query.
	prom := &fakeProm{}
	again := Sources{Prometheus: prom, Catalog: catalog, NodeParts: parts}
	second := Build(context.Background(), again, Request{Level: "workload", Target: "shop/Deployment/web", At: at.Add(4 * time.Minute)}, "s2")
	if parts.puts != 1 {
		t.Fatalf("node parts stored = %d, want 1 for the slot", parts.puts)
	}
	for _, q := range prom.ranges {
		if strings.Contains(q, `"instance", "worker-1"`) || strings.Contains(q, `"node", "worker-1"`) {
			t.Fatalf("node queried again in the same slot: %s", q)
		}
	}
	if second.NodeRefs[0].At != at {
		t.Fatalf("second snapshot node ref = %+v, want the part taken at %v", second.NodeRefs[0], at)
	}
	// A missing part leaves the snapshot partial, never silently complete.
	lost := Rebuild(Strip(second), nil)
	if lost.Families[FamilyMetrics].Status != StatusPartial {
		t.Fatalf("rebuilt without its part = %s, want partial", lost.Families[FamilyMetrics].Status)
	}
}

func TestEventsFromTheRecorder(t *testing.T) {
	since := at.Add(-8 * 24 * time.Hour)
	src := Sources{EventLog: func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error) {
		return []eventlog.Group{
			{Kind: "Pod", Namespace: "shop", Name: "api-7d9f-x1", Reason: "BackOff", Count: 40, First: at.Add(-3 * 24 * time.Hour), Last: at.Add(-time.Minute)},
			{Kind: "Pod", Namespace: "shop", Name: "cart-1", Reason: "BackOff", Count: 2, First: at.Add(-time.Hour), Last: at.Add(-time.Minute)},
		}, nil, since, nil
	}}
	snap := Build(context.Background(), src, Request{Level: "workload", Target: "shop/Deployment/api", At: at}, "s4")
	ev := snap.Families[FamilyEvents]
	groups := ev.Data.([]eventlog.Group)
	if ev.Status != StatusPresent || len(groups) != 1 || groups[0].Count != 40 {
		t.Fatalf("events = %+v, want present with the workload's group of 40, 3 days back", ev)
	}
	late := Sources{EventLog: func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error) {
		return nil, []eventlog.Loss{{Namespace: "shop", Minute: at.Add(-time.Hour), Dropped: 12}}, at.Add(-time.Hour), nil
	}}
	ev = Build(context.Background(), late, Request{Level: "workload", Target: "shop/Deployment/api", At: at}, "s5").Families[FamilyEvents]
	if ev.Status != StatusPartial || !strings.Contains(ev.Reason, "recorded since") || !strings.Contains(ev.Reason, "12 events") {
		t.Fatalf("events = %+v, want partial naming the late start and the loss", ev)
	}
}

// The events of api-gateway are not those of api.
func TestEventsOfTheWorkloadOnly(t *testing.T) {
	names := []struct{ kind, name string }{
		{"Deployment", "api"}, {"ReplicaSet", "api-7d9f"}, {"Pod", "api-7d9f-x1"},
		{"Deployment", "api-gateway"}, {"ReplicaSet", "api-gateway-5c8b"}, {"Pod", "api-gateway-5c8b-q2"}, {"Pod", "api-cache-0"},
	}
	src := Sources{
		EventLog: func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error) {
			var groups []eventlog.Group
			for _, n := range names {
				groups = append(groups, eventlog.Group{Kind: n.kind, Namespace: "shop", Name: n.name, Last: at.Add(-time.Minute)})
			}
			return groups, nil, at.Add(-8 * 24 * time.Hour), nil
		},
		PodOwner: func(_, pod string) (string, string, bool) {
			if pod == "api-cache-0" {
				return "StatefulSet", "api-cache", true
			}
			return "", "", false
		},
	}
	snap := Build(context.Background(), src, Request{Level: "workload", Target: "shop/Deployment/api", At: at}, "s6")
	var got []string
	for _, g := range snap.Families[FamilyEvents].Data.([]eventlog.Group) {
		got = append(got, g.Name)
	}
	if want := "api api-7d9f api-7d9f-x1"; strings.Join(got, " ") != want {
		t.Fatalf("events of %v, want %s", got, want)
	}
	if q, _ := podsOf("x", "shop", "Deployment", "api"); !strings.Contains(q, `created_by_kind="ReplicaSet"`) {
		t.Fatalf("podsOf = %s, want the pods of ReplicaSets only: a StatefulSet may be named api-cache", q)
	}
}
