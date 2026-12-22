package audit

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

// scopedRunner reads the same cluster at any scope.
func scopedRunner(t *testing.T, api *fakeAPI, store *memStore, scope ReportScope) *Runner {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	kube := NewKube(srv.URL, "", srv.Client())
	prom := &fakeProm{depth: 7200, series: map[string][]sources.RangeSeries{
		"node_filesystem": diskSeries(now.Add(-2*time.Hour), 25, 5*time.Minute, 0.6, 0.002),
	}}
	r := &Runner{Kube: kube, Prom: prom, PromURL: "http://prom", Store: store, Log: nopLog{}, Scope: scope,
		Writer: &CRWriter{Kube: kube, Namespace: "ruptura", InstanceName: "main", InstanceUID: "uid-1"},
		Now:    func() time.Time { return now }}
	r.restore()
	r.discovery = Discover(context.Background(), kube, prom, "http://prom", now)
	return r
}

func scopedReport(t *testing.T, scope ReportScope) Report {
	t.Helper()
	r := scopedRunner(t, newFakeAPI(), newMemStore(), scope)
	r.Pass(context.Background())
	report, ok := r.Latest()
	if !ok {
		t.Fatal("no report")
	}
	return report
}

// idsOf lists the levels and ids of every entry of a report.
func idsOf(r Report) []string {
	var ids []string
	for _, k := range slices.Concat(r.Risks, r.Findings, r.Ruptura.Risks, r.Ruptura.Findings) {
		ids = append(ids, k.Level+" "+k.ID)
	}
	for _, o := range slices.Concat(r.Ongoing, r.Ruptura.Ongoing) {
		ids = append(ids, "failing "+o.Workload)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func TestPass_ReportCoversItsScope(t *testing.T) {
	tests := []struct {
		name           string
		scope          ReportScope
		want, unwanted []string
		header, footer string
	}{
		{"cluster", ReportScope{Level: ReportCluster}, []string{"workload W1", "node N1", "namespace NS2", "cluster C1", "failing shop/db"}, nil,
			"\n\nScope: cluster\n\n", ""},
		{"empty means cluster", ReportScope{}, []string{"workload W1", "node N1", "namespace NS2", "cluster C1", "failing shop/db"}, nil,
			"\n\nScope: cluster\n\n", ""},
		{"namespace", ReportScope{Level: ReportNamespace}, []string{"workload W1", "namespace NS2", "failing shop/db"}, []string{"node ", "cluster "},
			"\n\nScope: namespace (1)\n\n", "Outside this scope: nodes, control plane, platform namespaces (default, kube-*, openshift-*)\n"},
		{"node", ReportScope{Level: ReportNode}, []string{"node N1", "failing shop/db"}, []string{"workload ", "namespace ", "cluster "},
			"\n\nScope: node (2)\n\n", "Outside this scope: control plane, namespaces, workloads that work\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			report := scopedReport(t, tt.scope)

			ids := idsOf(report)
			for _, want := range tt.want {
				if !slices.Contains(ids, want) {
					t.Errorf("lacks %q: %v", want, ids)
				}
			}
			for _, unwanted := range tt.unwanted {
				if slices.ContainsFunc(ids, func(id string) bool { return strings.HasPrefix(id, unwanted) }) {
					t.Errorf("has a %sentry: %v", unwanted, ids)
				}
			}
			page := renderFirstPage(Page(report, LangEnglish))
			if !strings.Contains(page, tt.header) {
				t.Errorf("no header %q:\n%s", tt.header, page)
			}
			if tt.footer == "" && strings.Contains(page, "Outside this scope") || !strings.HasSuffix(strings.TrimSpace(page), strings.TrimSpace(tt.footer)) {
				t.Errorf("the page does not end with %q:\n%s", tt.footer, page)
			}
		})
	}
}

func TestApply_ClusterChangesOnlyTheScopeLine(t *testing.T) {
	in := brokenInput()
	got := ReportScope{Level: ReportCluster}.on(in.Cluster).apply(in)
	got.Coverage.Scope = in.Coverage.Scope
	if !reflect.DeepEqual(got, in) {
		t.Errorf("the cluster scope changed the input:\n%+v\n%+v", got, in)
	}
}

// twoTeams is one failing workload in each of two namespaces, one of the
// platform, and a failing node.
func twoTeams() Input {
	pod := func(ns, name, node string) Pod { return Pod{Namespace: ns, Name: name, Node: node} }
	failing := func(ref string) Ongoing {
		return Ongoing{Card: "startup-stuck", Level: LevelWorkload, Target: ref, Workload: ref, Kind: "detected"}
	}
	labels := map[string][]map[string]string{
		ackKey(ackNamespace, "shop"):       {{"team": "a"}},
		ackKey(ackNamespace, "pay"):        {{"team": "b"}},
		ackKey(ackWorkload, "shop/api"):    {{"tier": "gold"}},
		ackKey(ackWorkload, "shop/worker"): {{"tier": "iron"}, {"tier": "tin"}},
	}
	return Input{Now: now,
		Cluster: Cluster{Now: now, Labels: labels, Namespaces: []string{"shop", "pay", "kube-system"}, Nodes: []Node{{Name: "n1"}},
			Pods: []Pod{pod("shop", "api", "n1"), pod("shop", "worker", ""), pod("pay", "api", "n1"), pod("kube-system", "dns", "n1")}},
		Ongoing: []Ongoing{failing("shop/api"), failing("shop/worker"), failing("pay/api"), failing("kube-system/dns"),
			{Card: "node_not_ready", Level: LevelNode, Target: "n1", Kind: "detected"},
			{Card: "saturation", Level: LevelWorkload, Target: "pay/api", Workload: "pay/api", Kind: "predicted"}},
		Incidents: Incidents{Items: []Incident{{Level: LevelWorkload, Workload: "shop/api"}, {Level: LevelWorkload, Workload: "pay/quiet"}, {Level: LevelNode, Workload: "n1"}}},
		OOMKills:  map[string]time.Time{"shop/api": now, "pay/api": now},
		Coverage: Coverage{Seen: []string{"pods", "nodes", "resourcequotas"},
			NotSeen: []Gap{{What: "nodes", Reason: "forbidden"}, {What: "limitranges", Reason: "forbidden"}, {What: "metrics", Reason: "none"}}}}
}

func TestApply_FiltersEveryPart(t *testing.T) {
	tests := []struct {
		name                              string
		scope                             ReportScope
		ongoing, incidents, kills, unread []string
		count                             int
	}{
		{"every namespace but the platform", ReportScope{Level: ReportNamespace},
			[]string{"shop/api", "shop/worker", "pay/api", "pay/api"}, []string{"shop/api", "pay/quiet"}, []string{"pay/api", "shop/api"}, []string{"limitranges", "metrics"}, 2},
		{"selected namespaces", ReportScope{Level: ReportNamespace, Namespaces: map[string]string{"team": "a"}},
			[]string{"shop/api", "shop/worker"}, []string{"shop/api"}, []string{"shop/api"}, []string{"limitranges", "metrics"}, 1},
		{"selected workloads, unknown labels left out", ReportScope{Level: ReportNamespace, Workloads: map[string]string{"tier": "gold"}},
			[]string{"shop/api"}, []string{"shop/api"}, []string{"shop/api"}, []string{"limitranges", "metrics"}, 2},
		{"two workloads of one name", ReportScope{Level: ReportNamespace, Workloads: map[string]string{"tier": "tin"}},
			[]string{"shop/worker"}, nil, nil, []string{"limitranges", "metrics"}, 2},
		{"nodes", ReportScope{Level: ReportNode, Namespaces: map[string]string{"team": "a"}},
			[]string{"shop/api", "pay/api", "kube-system/dns", "n1"}, []string{"shop/api", "n1"}, nil, []string{"nodes", "metrics"}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := twoTeams()
			got := tt.scope.on(in.Cluster).apply(in)

			ongoing := mapped(got.Ongoing, func(o Ongoing) string { return subject(o.Workload, o.Target) })
			incidents := mapped(got.Incidents.Items, func(i Incident) string { return i.Workload })
			var kills []string
			for ref := range got.OOMKills {
				kills = append(kills, ref)
			}
			slices.Sort(kills)
			unread := mapped(got.Coverage.NotSeen, func(g Gap) string { return g.What })
			for _, c := range []struct {
				what      string
				got, want []string
			}{{"ongoing", ongoing, tt.ongoing}, {"incidents", incidents, tt.incidents}, {"kills", kills, tt.kills}, {"unread", unread, tt.unread}} {
				if !slices.Equal(c.got, c.want) {
					t.Errorf("%s = %v, want %v", c.what, c.got, c.want)
				}
			}
			if got.Coverage.ScopeCount != tt.count {
				t.Errorf("count = %d, want %d", got.Coverage.ScopeCount, tt.count)
			}
			if !reflect.DeepEqual(in, twoTeams()) {
				t.Error("the input was changed")
			}
		})
	}
}

func TestPage_UnreadableScopeIsNeverHealthy(t *testing.T) {
	for scope, what := range map[string]string{ReportNamespace: "namespaces", ReportNode: "nodes"} {
		r := Report{GeneratedAt: now, Coverage: Coverage{Scope: scope, NotSeen: []Gap{{What: what, Reason: "forbidden"}}}}
		if got := Page(r, LangEnglish).State; got != StateWatch {
			t.Errorf("%s without %s is %s", scope, what, got)
		}
	}
}

func TestPage_ScopeInFrench(t *testing.T) {
	for _, level := range []string{ReportNamespace, ReportNode} {
		scope := ReportScope{Level: level, Namespaces: map[string]string{"a": "b"}, Workloads: map[string]string{"c": "d"}}
		for _, what := range scope.on(Cluster{}).leftOut() {
			if translate(LangFrench, what) == what {
				t.Errorf("no French for %q", what)
			}
		}
	}
	page := renderFirstPage(Page(scopedReport(t, ReportScope{Level: ReportNamespace}), LangFrench))
	if !strings.Contains(page, "\n\nPérimètre : namespace (1)\n\n") || !strings.Contains(page, "Hors de ce périmètre : serveurs (nodes), plan de contrôle") {
		t.Errorf("no French scope:\n%s", page)
	}
}

// Forecasts and changes of one scope say nothing about another.
func TestRunner_ScopeChangeRestartsTheScore(t *testing.T) {
	api, store := newFakeAPI(), newMemStore()
	pass := func(scope ReportScope) Report {
		r := scopedRunner(t, api, store, scope)
		r.Pass(context.Background())
		report, _ := r.Latest()
		return report
	}
	pass(ReportScope{})
	pass(ReportScope{Level: ReportCluster})
	if len(store.reports) != 1 {
		t.Fatalf("%d reports, want the one of the same scope", len(store.reports))
	}
	report := pass(ReportScope{Level: ReportNode})
	if len(store.reports) != 2 || report.Coverage.Scope != ReportNode || len(report.Changes.Resolved) != 0 {
		t.Fatalf("%d reports, resolved %+v; want a new report that compares with nothing", len(store.reports), report.Changes.Resolved)
	}
	pass(ReportScope{Level: ReportNode})
	if len(store.reports) != 2 {
		t.Fatal("a restart at the same scope wrote a report")
	}
}

func TestReport_ScopeInJSON(t *testing.T) {
	data, err := json.Marshal(scopedReport(t, ReportScope{Level: ReportNamespace}))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"scope":"namespace","scopeCount":1,"outsideScope":["nodes"`, `"scope":"namespace (1)"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("JSON lacks %s", want)
		}
	}
}

func TestNoReport(t *testing.T) {
	for scope, want := range map[string]string{
		"":              "",
		ReportCluster:   "",
		ReportNode:      "",
		ReportNamespace: "",
		"workload":      "No audit report at workload scope. Set scope to namespace, node or cluster.",
		"pod":           "No audit report at pod scope. Set scope to namespace, node or cluster.",
	} {
		if got := NoReport(scope); got != want {
			t.Errorf("NoReport(%q) = %q, want %q", scope, got, want)
		}
	}
}
