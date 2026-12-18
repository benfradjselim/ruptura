package audit

import (
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// line returns n hourly samples ending at now, from start rising by step.
func line(n int, every time.Duration, start, step float64) []failuremodes.Sample {
	out := make([]failuremodes.Sample, n)
	for i := range out {
		out[i] = failuremodes.Sample{At: now.Add(-time.Duration(n-1-i) * every), Ratio: start + step*float64(i)}
	}
	return out
}

func running(ns, name, node string, cts ...Container) Pod {
	return Pod{Namespace: ns, Name: name, Node: node, Phase: "Running", QoS: QoSBurstable, Owner: name + "-rs", OwnerKind: "ReplicaSet", Containers: cts}
}

func ids(rs []Risk) string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID+":"+r.Target)
	}
	return strings.Join(out, ",")
}

func TestW1NoLimitFindingAndNodeDeadline(t *testing.T) {
	c := Cluster{
		Now:   now,
		Nodes: []Node{{Name: "n1", AllocMem: 10 * gib}},
		Pods: []Pod{
			running("shop", "api", "n1", Container{Name: "app", MemRequest: gib}),
			running("shop", "db", "n1", Container{Name: "db", MemLimit: 2 * gib, MemRequest: 2 * gib}),
		},
		Series: Series{NodeMemBytes: map[string][]failuremodes.Sample{
			// 5 GiB to 7 GiB over 20 hours: 0.1 GiB/h, 30 hours to 10 GiB.
			"n1": line(21, time.Hour, 5*gib, 0.1*gib),
		}},
	}

	risks, findings, _ := Evaluate(c)

	if len(findings) != 1 || findings[0].ID != "NS2" {
		t.Fatalf("findings = %s, want NS2 only", ids(findings))
	}
	if len(risks) != 1 || risks[0].ID != "W1" || risks[0].Calibration != Ready {
		t.Fatalf("risks = %s, want a ready W1", ids(risks))
	}
	left := risks[0].Deadline.Sub(now)
	if left < 28*time.Hour || left > 32*time.Hour {
		t.Fatalf("deadline in %v, want about 30h", left)
	}
	if len(risks[0].Exposed) != 1 || risks[0].Exposed[0] != "shop/db" {
		t.Fatalf("exposed = %v", risks[0].Exposed)
	}
}

func TestW1WithoutSeriesIsAFinding(t *testing.T) {
	c := Cluster{Now: now, Nodes: []Node{{Name: "n1", AllocMem: gib}}, LimitRanges: map[string]bool{"shop": true},
		Pods: []Pod{running("shop", "api", "n1", Container{Name: "app"})}}

	_, findings, _ := Evaluate(c)

	if ids(findings) != "W1:shop/api-rs" {
		t.Fatalf("findings = %s", ids(findings))
	}
}

func TestW2PeakBelowLimit(t *testing.T) {
	series := line(48, 30*time.Minute, 60*mib, 0)
	series[10].Ratio = 120 * mib // peak at 94 % of 128 MiB
	series[11].Ratio = 121 * mib
	c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true},
		Pods:   []Pod{running("a", "p", "n1", Container{Name: "c", MemLimit: 128 * mib})},
		Series: Series{ContainerMem: map[string][]failuremodes.Sample{"a/p/c": series}}}

	risks, _, _ := Evaluate(c)

	var w2 *Risk
	for i := range risks {
		if risks[i].ID == "W2" {
			w2 = &risks[i]
		}
	}
	if w2 == nil || w2.Calibration != Calibrating || w2.Deadline != nil {
		t.Fatalf("want W2 calibrating without deadline under 24h of history, got %s", ids(risks))
	}

	long := line(60, 30*time.Minute, 60*mib, 0)
	long[5].Ratio, long[6].Ratio = 120*mib, 121*mib
	c.Series.ContainerMem["a/p/c"] = long
	risks, _, _ = Evaluate(c)
	for _, r := range risks {
		if r.ID == "W2" && (r.Calibration != Ready || r.Deadline == nil || !r.Deadline.After(now)) {
			t.Fatalf("want W2 ready with a future deadline, got %+v", r)
		}
	}
}

func TestW3TrendAndCalibration(t *testing.T) {
	limit := 512.0 * mib
	pod := running("a", "leak", "n1", Container{Name: "c", MemLimit: limit})
	tests := []struct {
		name        string
		series      []failuremodes.Sample
		calibration string
		hasDeadline bool
	}{
		// 3 h from 50 % to 80 %: 10 %/h, 2 h left, within 3x history.
		{"ready", line(37, 5*time.Minute, 0.5*limit, limit*0.3/36), Ready, true},
		// 2 h 30 rising slowly: deadline beyond 3x history stays calibrating.
		{"too far", line(31, 5*time.Minute, 0.5*limit, limit*0.01/24), Calibrating, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true}, Pods: []Pod{pod},
				Series: Series{ContainerMem: map[string][]failuremodes.Sample{"a/leak/c": tt.series}}}
			risks, _, _ := Evaluate(c)
			var w3 *Risk
			for i := range risks {
				if risks[i].ID == "W3" {
					w3 = &risks[i]
				}
			}
			if w3 == nil {
				t.Fatalf("no W3 in %s", ids(risks))
			}
			if w3.Calibration != tt.calibration || (w3.Deadline != nil) != tt.hasDeadline {
				t.Fatalf("calibration %s deadline %v", w3.Calibration, w3.Deadline)
			}
			if w3.Calibration == Calibrating && (w3.ReadyAt == nil || !w3.ReadyAt.After(now)) {
				t.Fatal("calibrating risk needs a future readyAt")
			}
		})
	}
}

// W3 is not listed under its floor: 30 minutes of a working set cannot tell a
// leak from a sawtooth, as the kindnet pods of run A2R showed.
func TestW3UnderTheFloorIsNotListed(t *testing.T) {
	limit := 50.0 * mib
	mibs := func(vs ...float64) []failuremodes.Sample {
		out := make([]failuremodes.Sample, len(vs))
		for i, v := range vs {
			out[i] = failuremodes.Sample{At: now.Add(-time.Duration(len(vs)-1-i) * 10 * time.Minute), Ratio: v * mib}
		}
		return out
	}
	tests := []struct {
		name   string
		series []failuremodes.Sample
	}{
		{"30 min at 60 % rising", line(7, 5*time.Minute, 0.6*limit, 0.01*limit)},
		{"run A2R kindnet-b5ckg", mibs(11.6, 25.3, 27.1, 25.0)},
		{"run A2R kindnet-j2cd8", mibs(11.4, 12.4, 21.9, 28.5)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true},
				Pods:   []Pod{running("a", "p", "n1", Container{Name: "c", MemLimit: limit})},
				Series: Series{ContainerMem: map[string][]failuremodes.Sample{"a/p/c": tt.series}}}

			risks, _, _ := Evaluate(c)

			if len(risks) != 0 {
				t.Fatalf("want no W3 under the floor, got %s", ids(risks))
			}
		})
	}
}

func TestW3FlatSeriesIsNoRisk(t *testing.T) {
	c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true},
		Pods:   []Pod{running("a", "p", "n1", Container{Name: "c", MemLimit: 512 * mib})},
		Series: Series{ContainerMem: map[string][]failuremodes.Sample{"a/p/c": line(100, 5*time.Minute, 300*mib, 0)}}}

	risks, findings, _ := Evaluate(c)

	if len(risks)+len(findings) != 0 {
		t.Fatalf("want nothing, got %s %s", ids(risks), ids(findings))
	}
}

func TestW4Recurrent(t *testing.T) {
	c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true}, Pods: []Pod{
		running("a", "loop", "n1", Container{Name: "c", MemLimit: mib, Waiting: "CrashLoopBackOff", LastReason: "OOMKilled", Restarts: 12}),
		running("a", "oom", "n1", Container{Name: "c", MemLimit: mib, LastReason: "OOMKilled", Restarts: 4, LastEndedAt: now.Add(-time.Hour)}),
		running("a", "old", "n1", Container{Name: "c", MemLimit: mib, LastReason: "OOMKilled", Restarts: 4, LastEndedAt: now.Add(-48 * time.Hour)}),
		running("a", "crash", "n1", Container{Name: "c", MemLimit: mib, Waiting: "CrashLoopBackOff", LastReason: "Error", Restarts: 3}),
	}}

	_, _, ongoing := Evaluate(c)

	if len(ongoing) != 3 {
		t.Fatalf("ongoing = %+v", ongoing)
	}
	if ongoing[0].Card != CardOOMLoop || !ongoing[0].Forgotten {
		t.Fatalf("first = %+v", ongoing[0])
	}
	if ongoing[2].Card != CardCrashLoop {
		t.Fatalf("third = %+v", ongoing[2])
	}
}

func TestN1DiskFilling(t *testing.T) {
	c := Cluster{Now: now, Series: Series{DiskUsed: map[string][]failuremodes.Sample{
		"n1:/var": line(25, time.Hour, 0.6, 0.01), // 24 h, 84 %, 16 h left
		"n2:/":    line(25, time.Hour, 0.3, 0),
	}}}

	risks, _, _ := Evaluate(c)

	if ids(risks) != "N1:n1:/var" || risks[0].Severity != SeverityCritical || risks[0].Confidence != ConfidenceMedium {
		t.Fatalf("risks = %s %+v", ids(risks), risks)
	}
}

func TestN2EvictionOrder(t *testing.T) {
	be := running("a", "be", "n1", Container{Name: "c"})
	be.QoS = QoSBestEffort
	g := running("a", "g", "n1", Container{Name: "c", MemLimit: 3 * gib, MemRequest: 3 * gib})
	g.QoS = QoSGuaranteed
	hungry := running("a", "hungry", "n1", Container{Name: "c", MemLimit: 4 * gib, MemRequest: 512 * mib})
	calm := running("a", "calm", "n1", Container{Name: "c", MemLimit: 4 * gib, MemRequest: 512 * mib})
	c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true},
		Nodes: []Node{{Name: "n1", AllocMem: 8 * gib}},
		Pods:  []Pod{g, calm, hungry, be},
		Series: Series{ContainerMem: map[string][]failuremodes.Sample{
			"a/hungry/c": {{At: now, Ratio: 2 * gib}},
			"a/calm/c":   {{At: now, Ratio: 600 * mib}},
		}}}

	_, findings, _ := Evaluate(c)

	var n2 *Risk
	for i := range findings {
		if findings[i].ID == "N2" {
			n2 = &findings[i]
		}
	}
	if n2 == nil {
		t.Fatalf("no N2 in %s", ids(findings))
	}
	want := "a/be,a/hungry,a/calm,a/g"
	if strings.Join(n2.Exposed, ",") != want {
		t.Fatalf("order = %v, want %s", n2.Exposed, want)
	}
}

func TestNS1QuotaCalibratingThenReady(t *testing.T) {
	c := Cluster{Now: now, Series: Series{QuotaUsed: map[string][]failuremodes.Sample{
		"team/compute/pods": line(5, 30*time.Minute, 0.6, 0.05),
	}}}
	risks, _, _ := Evaluate(c)
	if len(risks) != 1 || risks[0].Calibration != Calibrating {
		t.Fatalf("want calibrating NS1, got %+v", risks)
	}
	// 6 h of history: 0.2 to 0.8, 0.1 per hour, 2 h left.
	c.Series.QuotaUsed["team/compute/pods"] = line(13, 30*time.Minute, 0.2, 0.05)
	risks, _, _ = Evaluate(c)
	if len(risks) != 1 || risks[0].Calibration != Ready || risks[0].Deadline == nil {
		t.Fatalf("want ready NS1, got %+v", risks)
	}
}

func TestC1PDB(t *testing.T) {
	c := Cluster{Now: now, PDBs: []PDB{
		{Namespace: "a", Name: "zero", MaxUnavailable: "0", ExpectedPods: 3, CurrentHealthy: 3},
		{Namespace: "a", Name: "ok", MaxUnavailable: "1", ExpectedPods: 3, CurrentHealthy: 3, DisruptionsAllowed: 1},
		{Namespace: "a", Name: "degraded", MinAvailable: "2", ExpectedPods: 3, CurrentHealthy: 2},
		{Namespace: "a", Name: "empty", MinAvailable: "1"},
	}}

	_, findings, _ := Evaluate(c)

	if ids(findings) != "C1:a/zero" {
		t.Fatalf("findings = %s", ids(findings))
	}
}

func TestC2NMinusOne(t *testing.T) {
	ds := running("a", "agent", "n1", Container{Name: "c", MemRequest: gib, MemLimit: gib})
	ds.OwnerKind = "DaemonSet"
	c := Cluster{Now: now, LimitRanges: map[string]bool{"a": true},
		Nodes: []Node{{Name: "n1", AllocMem: 8 * gib}, {Name: "n2", AllocMem: 8 * gib}},
		Pods: []Pod{
			ds,
			running("a", "big", "n1", Container{Name: "c", MemRequest: 6 * gib, MemLimit: 6 * gib}),
			running("a", "mid", "n2", Container{Name: "c", MemRequest: 4 * gib, MemLimit: 4 * gib}),
		}}

	_, findings, _ := Evaluate(c)

	if ids(findings) != "C2:busiest node n1" {
		t.Fatalf("findings = %s", ids(findings))
	}
	c.Nodes = c.Nodes[:1]
	if _, findings, _ = Evaluate(c); len(findings) != 0 {
		t.Fatalf("single node: want no C2, got %s", ids(findings))
	}
}

func TestNextTimeOfDay(t *testing.T) {
	peak := time.Date(2026, 12, 14, 9, 30, 0, 0, time.UTC)
	if got := nextTimeOfDay(peak, now); !got.Equal(time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)) {
		t.Fatalf("got %v", got)
	}
	late := time.Date(2026, 12, 14, 18, 0, 0, 0, time.UTC)
	if got := nextTimeOfDay(late, now); !got.Equal(time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)) {
		t.Fatalf("got %v", got)
	}
}
