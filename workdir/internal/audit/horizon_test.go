package audit

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

// values returns samples every step, the last one now.
func values(step time.Duration, ratios ...float64) []failuremodes.Sample {
	out := make([]failuremodes.Sample, len(ratios))
	for i, v := range ratios {
		out[i] = failuremodes.Sample{At: now.Add(-time.Duration(len(ratios)-1-i) * step), Ratio: v}
	}
	return out
}

func evidenceText(r Risk) string {
	return strings.Join(mapped(r.Evidence, func(e Evidence) string { return e.Value }), "; ")
}

func TestHorizonTrend(t *testing.T) {
	// 5 days: 0.60 to 0.72 in the first half, 0.72 to 0.90 in the second.
	faster := slices.Concat(line(21, 3*time.Hour, 0.6, 0.006), nil)
	for i := 1; i <= 20; i++ {
		faster = append(faster, failuremodes.Sample{Ratio: 0.72 + 0.009*float64(i)})
	}
	for i := range faster {
		faster[i].At = now.Add(-time.Duration(len(faster)-1-i) * 3 * time.Hour)
	}
	dropped := slices.Concat(line(20, 3*time.Hour, 0.8, 0.002), line(20, 3*time.Hour, 0.5, 0.018))
	for i := range dropped {
		dropped[i].At = now.Add(-time.Duration(len(dropped)-1-i) * 3 * time.Hour)
	}
	tests := []struct {
		name     string
		samples  []failuremodes.Sample
		found    bool
		dated    bool
		unsteady bool
		evidence string
	}{
		{"steady and near", line(41, 3*time.Hour, 0.5, 0.01), true, true, false, "limit reached in about"},
		{"both halves rise at close rates", faster, true, true, false, "limit reached in about"},
		{"further than half the history", line(41, 3*time.Hour, 0.5, 0.005), true, false, false, "too far to date"},
		{"cleaned once, rising fast since", dropped, true, false, true, "rose at different rates"},
		{"flat", line(41, 3*time.Hour, 0.7, 0), false, false, false, ""},
		{"falling", line(41, 3*time.Hour, 0.9, -0.01), false, false, false, ""},
		{"more than 90 days away", line(41, 3*time.Hour, 0.5, 0.0005), false, false, false, ""},
		{"too young", values(time.Hour, 0.6, 0.7, 0.8), true, false, false, "of history"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			risk, ok := horizonTrend(Risk{ID: "N1"}, tt.samples, FloorDiskTrend, now)

			if ok != tt.found {
				t.Fatalf("found = %v, want %v: %+v", ok, tt.found, risk)
			}
			if !ok {
				return
			}
			if (risk.Deadline != nil) != tt.dated || receded(risk) != tt.unsteady || !strings.Contains(evidenceText(risk), tt.evidence) {
				t.Fatalf("got deadline %v, unsteady %v, evidence %q", risk.Deadline, receded(risk), evidenceText(risk))
			}
			if tt.dated {
				checkRange(t, risk)
			}
			if !tt.dated && (risk.Calibration != Calibrating || risk.ReadyAt == nil || !risk.ReadyAt.After(now)) {
				t.Fatalf("an undated risk says when to look again, got %+v", risk)
			}
		})
	}
}

// checkRange checks that no date goes past half of the history.
func checkRange(t *testing.T, r Risk) {
	t.Helper()
	last := now.Add(time.Duration(r.History) / 2)
	if r.Deadline.After(last) || (r.DeadlineMax != nil && r.DeadlineMax.After(last)) {
		t.Fatalf("a date goes past half the history: %v, %v, history %v", r.Deadline, r.DeadlineMax, r.History)
	}
	if r.DeadlineMin == nil || r.DeadlineMin.After(*r.Deadline) {
		t.Fatalf("no early date before %v: %v", r.Deadline, r.DeadlineMin)
	}
	if !strings.Contains(evidenceText(r), "between ") {
		t.Fatalf("the evidence gives no range: %q", evidenceText(r))
	}
}

func TestNS3VolumeFilling(t *testing.T) {
	c := Cluster{Now: now, Series: Series{VolumeUsed: map[string][]failuremodes.Sample{
		"shop/data": line(25, time.Hour, 0.7, 0.01),
		"shop/logs": line(25, time.Hour, 0.3, 0),
	}}}

	risks, _, _ := Evaluate(c)

	if ids(risks) != "NS3:shop/data" || risks[0].Card != "persistent-volume-filling" || risks[0].Deadline == nil {
		t.Fatalf("risks = %s %+v", ids(risks), risks)
	}
	if got := objectAdvice("NS3", involved{target: "shop/data"}).Command; got != "oc describe pvc data -n shop" {
		t.Fatalf("command = %q", got)
	}
}

func TestReadSeries_OneDiskOneKey(t *testing.T) {
	points := []sources.Point{{T: float64(now.Unix()), V: 0.8}}
	on := func(device, mount string) sources.RangeSeries {
		return sources.RangeSeries{Labels: map[string]string{"node": "n1", "device": device, "mountpoint": mount}, Points: points}
	}
	prom := &fakeProm{series: map[string][]sources.RangeSeries{
		"node_filesystem": {on("/dev/sda4", "/etc"), on("/dev/sda4", "/var"), on("/dev/sda4", "/sysroot"), on("/dev/sda3", "/boot")},
		"kubelet_volume":  {{Labels: map[string]string{"namespace": "shop", "persistentvolumeclaim": "data"}, Points: points}},
	}}
	c := Cluster{Now: now, Series: Series{DiskUsed: map[string][]failuremodes.Sample{}, VolumeUsed: map[string][]failuremodes.Sample{}}}

	gaps := readSeries(context.Background(), prom, Discovery{Has: map[string]bool{"node_filesystem_avail_bytes": true, "kubelet_volume_stats_capacity_bytes": true}}, &c)

	if len(gaps) != 0 || strings.Join(sortedKeys(c.Series.DiskUsed), ",") != "n1:/boot,n1:/var" {
		t.Fatalf("disks = %v, gaps = %v", sortedKeys(c.Series.DiskUsed), gaps)
	}
	if len(c.Series.VolumeUsed["shop/data"]) != 1 {
		t.Fatalf("volumes = %v", c.Series.VolumeUsed)
	}
}

func TestNS1_LongHorizon(t *testing.T) {
	tests := []struct {
		name    string
		samples []failuremodes.Sample
		dated   bool
		text    string
	}{
		{"steady rise", line(41, 3*time.Hour, 0.5, 0.0105), true, "now at 92 % of the limit"},
		{"too far to date", line(41, 3*time.Hour, 0.2, 0.0018), false, "too far to date"},
		{"rises only lately", values(3*time.Hour, 0.5, 0.5, 0.5, 0.5, 0.5, 0.5, 0.6, 0.7, 0.8, 0.9, 0.95), false, "only the second half"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Cluster{Now: now, Series: Series{QuotaUsed: map[string][]failuremodes.Sample{"shop/team/requests.cpu": tt.samples}}}

			got := quotaExhausted(c)

			if len(got) != 1 || (got[0].Deadline != nil) != tt.dated || !strings.Contains(evidenceText(got[0]), tt.text) {
				t.Fatalf("got %+v, want dated=%v with %q", got, tt.dated, tt.text)
			}
			if tt.dated {
				checkRange(t, got[0])
			}
		})
	}
}

func TestQueryQuotaUsed_IgnoresZeroLimits(t *testing.T) {
	if !strings.Contains(QueryQuotaUsed, `(kube_resourcequota{type="hard"} > 0)`) {
		t.Fatalf("a limit of 0 forbids the object, it does not fill: %s", QueryQuotaUsed)
	}
}
