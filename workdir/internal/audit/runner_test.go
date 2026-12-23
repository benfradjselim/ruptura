package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

type nopLog struct{}

func (nopLog) Info(string, ...any) {}

func (nopLog) Warn(string, ...any) {}

func diskSeries(start time.Time, n int, step time.Duration, from, rise float64) []sources.RangeSeries {
	points := make([]sources.Point, n)
	for i := range points {
		points[i] = sources.Point{T: float64(start.Add(time.Duration(i) * step).Unix()), V: from + rise*float64(i)}
	}
	return []sources.RangeSeries{{Labels: map[string]string{"node": "n1", "mountpoint": "/var"}, Points: points}}
}

func TestRunnerCadenceAndCRWriter(t *testing.T) {
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	kube := NewKube(srv.URL, "", srv.Client())
	clock := now
	prom := &fakeProm{depth: 7200, series: map[string][]sources.RangeSeries{
		"node_filesystem": diskSeries(now.Add(-2*time.Hour), 25, 5*time.Minute, 0.6, 0.002),
	}}
	store := newMemStore()
	r := &Runner{Kube: kube, Prom: prom, PromURL: "http://prom", Store: store, Log: nopLog{},
		Writer: &CRWriter{Kube: kube, Namespace: "ruptura", InstanceName: "main", InstanceUID: "uid-1"},
		Now:    func() time.Time { return clock }}
	r.restore()
	r.discovery = Discover(context.Background(), kube, prom, "http://prom", clock)

	r.Pass(context.Background())

	latest, ok := r.Latest()
	if !ok || latest.Type != TypeInitial || len(store.reports) != 1 || len(api.reports) != 1 {
		t.Fatalf("want one initial report, got %d stored, %d objects, %+v", len(store.reports), len(api.reports), latest.Type)
	}
	for _, want := range []string{"W1", "N1", "NS2", "C1"} {
		if !strings.Contains(store.reports[0], `"id":"`+want+`"`) {
			t.Fatalf("initial report lacks %s: %s", want, store.reports[0])
		}
	}
	if len(latest.Ongoing) != 1 || latest.Ongoing[0].Card != CardOOMLoop {
		t.Fatalf("ongoing = %+v", latest.Ongoing)
	}
	obj := api.reports["main-initial-20261216-1200"]
	status, _ := obj["status"].(map[string]any)
	if status == nil || status["fullReport"] != "/api/v2/audit/reports/initial-20261216-1200" {
		t.Fatalf("status = %v", obj)
	}
	owners := obj["metadata"].(map[string]any)["ownerReferences"].([]any)
	if owners[0].(map[string]any)["uid"] != "uid-1" {
		t.Fatalf("owner = %v", owners)
	}

	clock = clock.Add(PassInterval)
	r.Pass(context.Background())
	if len(store.reports) != 1 {
		t.Fatal("a pass within the day must not write a report")
	}

	// A day later, with nothing new, no daily report.
	clock = clock.Add(dailyEvery)
	r.Pass(context.Background())
	if len(store.reports) != 1 {
		t.Fatalf("daily without changes was written: %d", len(store.reports))
	}

	// Something new: the daily report is written.
	api.lists["/apis/policy/v1/poddisruptionbudgets"] = `[]`
	r.Pass(context.Background())
	if len(store.reports) != 2 || !strings.Contains(store.reports[1], `"type":"daily"`) || !strings.Contains(store.reports[1], `"resolved":["C1|shop/db"]`) {
		t.Fatalf("daily = %v", store.reports[len(store.reports)-1])
	}

	clock = now.Add(weeklyEvery)
	r.Pass(context.Background())
	if !strings.Contains(store.reports[len(store.reports)-1], `"type":"weekly"`) {
		t.Fatal("weekly report not written after 7 days")
	}

	// A restart keeps the written reports: no second initial.
	r2 := &Runner{Kube: kube, Prom: prom, Store: store, Log: nopLog{}, Now: func() time.Time { return clock }}
	r2.restore()
	if typ, _ := r2.due(clock.Add(time.Hour)); typ != "" {
		t.Fatalf("after restart, due = %q", typ)
	}
}

func TestCRWriterPrunesAndTruncates(t *testing.T) {
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	w := &CRWriter{Kube: NewKube(srv.URL, "", srv.Client()), Namespace: "ruptura", InstanceName: "main"}
	var many []Risk
	for i := 0; i < 80; i++ {
		many = append(many, Risk{ID: "W3", Target: fmt.Sprintf("a/p%d/c", i), Summary: strings.Repeat("x", 4000)})
	}

	for i := 0; i < KeepReports+2; i++ {
		r := Report{ID: fmt.Sprintf("daily-%02d", i), Type: TypeDaily, Risks: many}
		if err := w.Write(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		if err := w.Prune(context.Background()); err != nil {
			t.Fatal(err)
		}
	}

	if len(api.reports) != KeepReports {
		t.Fatalf("kept %d reports", len(api.reports))
	}
	if _, ok := api.reports["main-daily-00"]; ok {
		t.Fatal("oldest report not pruned")
	}
	status := api.reports["main-daily-31"]["status"].(map[string]any)
	data, _ := json.Marshal(status)
	if status["truncated"] != true || len(data) > maxStatusBytes {
		t.Fatalf("truncated %v, %d bytes", status["truncated"], len(data))
	}
}

func TestHistoryGap(t *testing.T) {
	if len(historyGap(false, 0)) != 0 || len(historyGap(true, 25*time.Hour)) != 0 {
		t.Fatal("no gap expected")
	}
	if g := historyGap(true, 2*time.Hour); len(g) != 1 || !strings.Contains(g[0].Reason, "2 hours") {
		t.Fatalf("gap = %+v", g)
	}
}

func TestLatestIsNotChangedByTheWrite(t *testing.T) {
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	kube := NewKube(srv.URL, "", srv.Client())
	store := newMemStore()
	r := &Runner{Kube: kube, Store: store, Log: nopLog{}, Now: func() time.Time { return now }}
	r.restore()
	r.pending[TypeInitial] = []Outcome{{Key: "older", Result: OutcomePredicted}}

	r.Pass(context.Background())

	latest, _ := r.Latest()
	if latest.Outcomes.Predicted != 0 {
		t.Fatalf("latest pass shows the accumulated outcomes: %+v", latest.Outcomes)
	}
	if !strings.Contains(store.reports[0], `"predicted":1`) {
		t.Fatalf("written report lacks the accumulated outcome: %s", store.reports[0])
	}
}

func TestPassWithdrawsARecedingDeadline(t *testing.T) {
	clock := now
	ahead := 40 * time.Minute
	engine := func(context.Context) ([]Ongoing, []Risk, error) {
		return nil, []Risk{deadlineRisk("NS1", clock.Add(ahead))}, nil
	}
	srv := httptest.NewServer(newFakeAPI())
	defer srv.Close()
	r := &Runner{Kube: NewKube(srv.URL, "", srv.Client()), Store: newMemStore(), Log: nopLog{}, Engine: engine,
		Now: func() time.Time { return clock }}
	r.restore()
	find := func() Risk {
		latest, _ := r.Latest()
		for _, x := range latest.Risks {
			if x.ID == "NS1" {
				return x
			}
		}
		t.Fatal("no NS1 in the pass")
		return Risk{}
	}

	r.Pass(context.Background())
	if find().Deadline == nil {
		t.Fatal("first pass: want the deadline shown")
	}

	// The trend stopped: the deadline stays 40 minutes ahead, 15 minutes later.
	clock = clock.Add(PassInterval)
	r.Pass(context.Background())
	if got := find(); got.Deadline != nil || got.Calibration != Calibrating {
		t.Fatalf("second pass: want no deadline, got %s %v", got.Calibration, got.Deadline)
	}
}

func TestPass_LatestHasAuditPassType(t *testing.T) {
	api := newFakeAPI()
	srv := httptest.NewServer(api)
	defer srv.Close()
	kube := NewKube(srv.URL, "", srv.Client())
	clock := now
	store := newMemStore()
	r := &Runner{Kube: kube, Store: store, Log: nopLog{},
		Writer: &CRWriter{Kube: kube, Namespace: "ruptura", InstanceName: "main"},
		Now:    func() time.Time { return clock }}
	r.restore()
	r.Pass(context.Background())
	clock = clock.Add(time.Hour)

	r.Pass(context.Background())

	latest, _ := r.Latest()
	if latest.Type != TypeAuditPass || !strings.HasPrefix(latest.ID, "pass-") {
		t.Fatalf("latest pass = %q %q, want type %q", latest.Type, latest.ID, TypeAuditPass)
	}
	if len(api.reports) != 1 || len(store.reports) != 1 {
		t.Fatalf("an audit pass was written: %d objects, %d stored", len(api.reports), len(store.reports))
	}
}

func TestCoverage_GapOnce(t *testing.T) {
	r := &Runner{discovery: Discovery{Gaps: []Gap{{What: "poddisruptionbudgets", Reason: "not readable: missing get/list in the reader ClusterRole"}}}}

	got := r.coverage([]Gap{{What: "poddisruptionbudgets", Reason: "GET /apis/policy/v1/poddisruptionbudgets?limit=500: forbidden by RBAC"}, {What: "resourcequotas", Reason: "timeout"}}, Cluster{})

	if len(got.NotSeen) != 2 || got.NotSeen[0].Reason != "not readable: missing get/list in the reader ClusterRole" || got.NotSeen[1].What != "resourcequotas" {
		t.Fatalf("notSeen = %+v, want the PDB gap once, as discovery wrote it, and the other gap", got.NotSeen)
	}
}

// Without a quota there is nothing to measure. The line stays when the quotas
// could not be read, or when one exists and Prometheus does not measure it.
func TestPass_QuotaGap(t *testing.T) {
	const quotas = "/api/v1/resourcequotas"
	tests := []struct {
		name   string
		change func(*fakeAPI)
		want   []string
	}{
		{"no quota", func(a *fakeAPI) { a.lists[quotas] = `[]` }, nil},
		{"a quota without a measure", func(*fakeAPI) {}, []string{seriesQuota}},
		{"quotas not readable", func(a *fakeAPI) { a.lists[quotas] = `[]`; a.forbidden[quotas] = true }, []string{"resourcequotas", seriesQuota}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeAPI()
			tt.change(api)
			srv := httptest.NewServer(api)
			defer srv.Close()
			r := &Runner{Kube: NewKube(srv.URL, "", srv.Client()), Prom: &fakeProm{}, Store: newMemStore(), Log: nopLog{}, Now: func() time.Time { return now }}
			r.discovery = Discover(context.Background(), r.Kube, r.Prom, "http://prometheus", now)
			r.restore()
			r.Pass(context.Background())
			latest, _ := r.Latest()
			var got []string
			for _, g := range latest.Coverage.NotSeen {
				if strings.Contains(g.What, "quota") {
					got = append(got, g.What)
				}
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("not seen = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestPass_UnverifiedStartIsNotAFailure(t *testing.T) {
	srv := httptest.NewServer(newFakeAPI())
	defer srv.Close()
	r := &Runner{Kube: NewKube(srv.URL, "", srv.Client()), Store: newMemStore(), Log: nopLog{}, Now: func() time.Time { return now },
		UnverifiedStarts: func() []string { return []string{"shop/web-1", "shop/web-2"} }}
	r.restore()
	r.Pass(context.Background())
	latest, _ := r.Latest()
	want := Gap{What: gapStarts, Reason: "the state of 2 pods with a failed-start event could not be read, such as shop/web-1, shop/web-2"}
	if !slices.Contains(latest.Coverage.NotSeen, want) {
		t.Errorf("not seen = %+v, want %+v", latest.Coverage.NotSeen, want)
	}
	for _, o := range latest.Ongoing {
		if strings.Contains(o.Workload, "shop/web") {
			t.Errorf("an unverified start is reported as a failure: %+v", o)
		}
	}
	if french := translate(LangFrench, want.Reason); french == want.Reason {
		t.Error("no French for the unverified starts")
	}
}

// A volume kept after its instance was deleted holds the last reports, but the
// new instance has none to show: it writes one at once, compared with the last.
func TestRunnerReportsAtOnceOnAKeptVolume(t *testing.T) {
	tests := []struct {
		name, uid string
		forbidden bool
		want      int
	}{
		{"restart of the same instance", "uid-1", false, 1},
		{"new instance on the volume of the former one", "uid-2", false, 2},
		{"reports not readable", "uid-2", true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeAPI()
			srv := httptest.NewServer(api)
			defer srv.Close()
			kube, store, clock := NewKube(srv.URL, "", srv.Client()), newMemStore(), now
			start := func(uid string) *Runner {
				r := &Runner{Kube: kube, Store: store, Log: nopLog{}, Now: func() time.Time { return clock },
					Writer: &CRWriter{Kube: kube, Namespace: "ruptura", InstanceName: "main", InstanceUID: uid}}
				r.restore()
				r.Pass(context.Background())
				return r
			}
			start("uid-1")
			clock = clock.Add(time.Hour)
			api.forbidden["/apis/ruptura.io/v1alpha1/namespaces/ruptura/rupturareports"] = tt.forbidden

			r := start(tt.uid)
			clock = clock.Add(PassInterval)
			r.Pass(context.Background())

			if len(store.reports) != tt.want {
				t.Fatalf("%d reports stored, want %d", len(store.reports), tt.want)
			}
			if last := store.reports[len(store.reports)-1]; tt.want == 2 && (!strings.Contains(last, `"type":"initial"`) || !strings.Contains(last, `"stillOpen":["`)) {
				t.Errorf("the report is not an initial one compared with the last: %s", last)
			}
		})
	}
}
