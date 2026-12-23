package audit

import (
	"context"
	"math"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

func TestMergeKeepsOlderOwnSamples(t *testing.T) {
	own := []failuremodes.Sample{{At: now.Add(-5 * time.Hour), Ratio: 1}, {At: now.Add(-30 * time.Minute), Ratio: 2}}
	prom := []failuremodes.Sample{{At: now.Add(-time.Hour), Ratio: 3}, {At: now, Ratio: 4}}

	got := merge(own, prom)

	if len(got) != 3 || got[0].Ratio != 1 || got[2].Ratio != 4 {
		t.Fatalf("merge = %+v", got)
	}
	if len(merge(own, nil)) != 2 {
		t.Fatal("own only")
	}
}

func TestNodeOfNamesNodesByAddress(t *testing.T) {
	byIP := nodesByIP([]Node{{Name: "ra-worker", Addresses: []string{"10.89.0.3", "ra-worker"}}})
	tests := []struct {
		labels map[string]string
		want   string
	}{
		{map[string]string{"node": "n1", "instance": "10.0.0.1:9100"}, "n1"},
		{map[string]string{"instance": "10.89.0.3:9100"}, "ra-worker"},
		{map[string]string{"instance": "10.9.9.9:9100"}, "10.9.9.9"},
		{map[string]string{"instance": "host-without-port"}, "host-without-port"},
	}
	for _, tt := range tests {
		if got := nodeOf(tt.labels, byIP); got != tt.want {
			t.Errorf("nodeOf(%v) = %s, want %s", tt.labels, got, tt.want)
		}
	}
}

// rangeProm answers every range query with fixed series.
type rangeProm struct{ fakeProm }

func (p *rangeProm) QueryRange(_ context.Context, q string, _, _ time.Time, _ time.Duration) ([]sources.RangeSeries, error) {
	return p.series[q], nil
}

func TestReadSeriesKeepsRootMountAndDropsEmptySeries(t *testing.T) {
	srv := httptest.NewServer(newFakeAPI())
	defer srv.Close()
	pts := func(v float64) []sources.Point {
		return []sources.Point{{T: float64(now.Add(-time.Hour).Unix()), V: v}, {T: float64(now.Unix()), V: v}}
	}
	prom := &rangeProm{fakeProm{series: map[string][]sources.RangeSeries{
		QueryDiskUsed: {
			{Labels: map[string]string{"node": "n1", "mountpoint": "/"}, Points: pts(0.5)},
			{Labels: map[string]string{"node": "n1", "mountpoint": ""}, Points: pts(0.5)},
		},
		QueryQuotaUsed: {
			{Labels: map[string]string{"namespace": "a", "resourcequota": "q", "resource": "services.loadbalancers"}, Points: pts(math.NaN())},
			{Labels: map[string]string{"namespace": "a", "resourcequota": "q"}, Points: pts(0.5)},
		},
	}}}
	d := Discovery{Has: map[string]bool{"node_filesystem_avail_bytes": true, "kube_resourcequota": true}}

	c, _ := Collect(context.Background(), NewKube(srv.URL, "", srv.Client()), prom, newMemStore(), d, now)

	if len(c.Series.DiskUsed["n1:/"]) != 2 || len(c.Series.DiskUsed) != 1 {
		t.Fatalf("disk series = %v", c.Series.DiskUsed)
	}
	if _, ok := c.Series.QuotaUsed["a/q/services.loadbalancers"]; ok {
		t.Fatal("a NaN-only quota series must be dropped")
	}
	for key := range c.Series.QuotaUsed {
		if key == "a/q/" || key == "a/q" {
			t.Fatalf("quota key with a missing label kept: %q", key)
		}
	}
}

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

func (m *memStore) AuditReport(id string) ([]byte, bool, error) {
	for _, r := range m.reports {
		if strings.Contains(r, `"id":"`+id+`"`) {
			return []byte(r), true, nil
		}
	}
	return nil, false, nil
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
