package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

// memStore is an in-memory ReportStore.
type memStore struct {
	samples map[string][]failuremodes.Sample
	reports []string
	ledger  []byte
}

func newMemStore() *memStore { return &memStore{samples: map[string][]failuremodes.Sample{}} }

func (m *memStore) AppendAuditSample(key string, at time.Time, v float64) error {
	m.samples[key] = append(m.samples[key], failuremodes.Sample{At: at, Ratio: v})
	return nil
}

func (m *memStore) AuditSamples(key string, from time.Time) ([]failuremodes.Sample, error) {
	var out []failuremodes.Sample
	for _, s := range m.samples[key] {
		if !s.At.Before(from) {
			out = append(out, s)
		}
	}
	return out, nil
}

func (m *memStore) PutAuditReport(_ time.Time, _ string, data []byte) error {
	m.reports = append(m.reports, string(data))
	return nil
}

func (m *memStore) LatestAuditReport(typ string) ([]byte, bool, error) {
	for i := len(m.reports) - 1; i >= 0; i-- {
		if typ == "" || strings.Contains(m.reports[i], `"type":"`+typ+`"`) {
			return []byte(m.reports[i]), true, nil
		}
	}
	return nil, false, nil
}

func (m *memStore) PutAuditLedger(data []byte) error { m.ledger = data; return nil }

func (m *memStore) AuditLedger() ([]byte, bool, error) {
	return m.ledger, m.ledger != nil, nil
}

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
