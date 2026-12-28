package audit

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

func TestBuild_CountsByScopeKeepsEveryEntry(t *testing.T) {
	var findings []Risk
	for i := range 93 {
		ref := "openshift-monitoring/w" + string(rune('A'+i%26)) + strings.Repeat("x", i/26)
		findings = append(findings, Risk{ID: "W1", Level: LevelWorkload, Target: ref, Workload: ref})
	}
	for i := range 52 {
		findings = append(findings, Risk{ID: "NS2", Level: LevelNamespace, Target: "openshift-" + strings.Repeat("n", i+1)})
	}
	findings = append(findings,
		Risk{ID: "W1", Level: LevelWorkload, Target: "shop/api", Workload: "shop/api"},
		Risk{ID: "N2", Level: LevelNode, Target: "n1"},
		Risk{ID: "C1", Level: LevelCluster, Target: "shop/db"},
		Risk{ID: "W1", Level: LevelWorkload, Target: "ruptura-system/engine", Workload: "ruptura-system/engine"})

	report, _ := Build(Input{Now: now, Findings: findings}, NewLedger())

	if report.SchemaVersion != SchemaVersion || SchemaVersion == "" {
		t.Fatalf("schemaVersion = %q", report.SchemaVersion)
	}
	if got := len(report.allRisks()); got != len(findings) {
		t.Fatalf("%d entries listed, want all %d", got, len(findings))
	}
	platform, tenant := report.CountsByScope[ScopePlatform], report.CountsByScope[ScopeTenant]
	if platform["W1"] != 93 || platform["NS2"] != 52 || platform["N2"] != 1 || tenant["W1"] != 2 || tenant["C1"] != 1 {
		t.Fatalf("countsByScope = %v", report.CountsByScope)
	}
	for _, r := range report.allRisks() {
		if r.Scope == "" {
			t.Fatalf("%s has no scope", r.Key())
		}
	}
}

func TestBuild_KeepsTheFourLevels(t *testing.T) {
	risks := []Risk{
		{ID: "W2", Level: LevelWorkload, Target: "shop/api", Workload: "shop/api"},
		{ID: "N1", Level: LevelNode, Target: "n1:/var"},
		{ID: "NS1", Level: LevelNamespace, Target: "shop/compute/pods"},
		{ID: "C2", Level: LevelCluster, Target: "busiest node n1"},
	}
	report, _ := Build(Input{Now: now, Risks: risks}, NewLedger())
	var levels []string
	for _, r := range report.Risks {
		levels = append(levels, r.Level)
	}
	if want := []string{LevelWorkload, LevelNode, LevelNamespace, LevelCluster}; !slices.Equal(levels, want) {
		t.Fatalf("levels = %v, want %v", levels, want)
	}
}

func evenly(step time.Duration, from time.Time, n int) []failuremodes.Sample {
	out := make([]failuremodes.Sample, n)
	for i := range out {
		out[i] = failuremodes.Sample{At: from.Add(time.Duration(i) * step), Ratio: 0.5}
	}
	return out
}

func TestSpanSkipsHoles(t *testing.T) {
	start := now.Add(-10 * 24 * time.Hour)
	tests := []struct {
		name    string
		samples []failuremodes.Sample
		want    time.Duration
	}{
		{"none", nil, 0},
		{"one sample", evenly(time.Hour, start, 1), 0},
		{"no hole", evenly(15*time.Minute, start, 9), 2 * time.Hour},
		{"widest Prometheus step is no hole", evenly(90*time.Minute, start, 5), 6 * time.Hour},
		{"a stop of nine days does not count", append(evenly(15*time.Minute, start, 5), evenly(15*time.Minute, now.Add(-time.Hour), 5)...), 2 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reversed := slices.Clone(tt.samples)
			slices.Reverse(reversed)
			for _, samples := range [][]failuremodes.Sample{tt.samples, reversed} {
				if got := span(samples); got != tt.want {
					t.Fatalf("span = %s, want %s", got, tt.want)
				}
			}
		})
	}
}

func TestBuild_HistoryIsWhatTheSamplesCover(t *testing.T) {
	c := Cluster{Series: Series{
		ContainerMem: map[string][]failuremodes.Sample{"shop/api/app": evenly(time.Hour, now.Add(-5*time.Hour), 6)},
		DiskUsed:     map[string][]failuremodes.Sample{"n1:/var": evenly(time.Hour, now.Add(-2*time.Hour), 3)},
	}}
	report, _ := Build(Input{Now: now, Cluster: c}, NewLedger())
	if time.Duration(report.HistoryDepth) != 5*time.Hour {
		t.Fatalf("historyDepth = %s without any risk, want 5h", time.Duration(report.HistoryDepth))
	}
}

func TestBuild_AcknowledgedStaysListedAndCounted(t *testing.T) {
	c := Cluster{Acknowledged: map[string]string{
		"workload|shop/api": "known, fix in March", "node|n1": "", "namespace|shop": "small", "quota|dev/compute": "ok", "pdb|shop/db": "wanted",
	}}
	risks := []Risk{
		{ID: "N1", Level: LevelNode, Target: "n1:/var"},
		{ID: "W2", Level: LevelWorkload, Target: "shop/other/app", Workload: "shop/other"},
	}
	findings := []Risk{
		{ID: "W1", Level: LevelWorkload, Target: "shop/api", Workload: "shop/api"},
		{ID: "NS2", Level: LevelNamespace, Target: "shop"},
		{ID: "NS1", Level: LevelNamespace, Target: "dev/compute/pods"},
		{ID: "C1", Level: LevelCluster, Target: "shop/db"},
	}
	ongoing := []Ongoing{{Card: CardOOMLoop, Level: LevelWorkload, Target: "shop/api/app", Workload: "shop/api", Kind: "detected"}}

	report, _ := Build(Input{Now: now, Cluster: c, Risks: risks, Findings: findings, Ongoing: ongoing}, NewLedger())

	notes := map[string]string{}
	for _, r := range report.allRisks() {
		if r.Acknowledged {
			notes[r.ID] = r.AcknowledgedNote
		}
	}
	want := map[string]string{"N1": "", "W1": "known, fix in March", "NS2": "small", "NS1": "ok", "C1": "wanted"}
	for id, note := range want {
		if got, ok := notes[id]; !ok || got != note {
			t.Errorf("%s: acknowledged %v, note %q, want %q", id, ok, got, note)
		}
	}
	if len(notes) != len(want) || len(report.allRisks()) != 6 {
		t.Fatalf("acknowledged = %v over %d entries", notes, len(report.allRisks()))
	}
	if len(report.Ongoing) != 1 || !report.Ongoing[0].Acknowledged || report.Outcomes.AlreadyOngoing+report.Outcomes.Missed != 1 {
		t.Fatalf("ongoing = %+v, outcomes = %+v", report.Ongoing, report.Outcomes)
	}
	if md := Markdown(report); !strings.Contains(md, "Acknowledged: known, fix in March") {
		t.Fatalf("markdown does not show the acknowledgement:\n%s", md)
	}
}

func TestAcknowledgement(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]string
		want        string
		ok          bool
	}{
		{"absent", nil, "", false},
		{"withdrawn", map[string]string{AnnotationAcknowledged: "false"}, "", false},
		{"no note", map[string]string{AnnotationAcknowledged: "true"}, "", true},
		{"note", map[string]string{AnnotationAcknowledged: " waiting for v2 "}, "waiting for v2", true},
		{"markup", map[string]string{AnnotationAcknowledged: "a\n# b `c` | <d>"}, "a # b c d", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := meta{Annotations: tt.annotations}.acknowledgement()
			if got != tt.want || ok != tt.ok {
				t.Fatalf("got %q %v, want %q %v", got, ok, tt.want, tt.ok)
			}
		})
	}
	long, _ := meta{Annotations: map[string]string{AnnotationAcknowledged: strings.Repeat("é", 500)}}.acknowledgement()
	if n := len([]rune(long)); n != maxNote {
		t.Fatalf("note of %d characters, want %d", n, maxNote)
	}
}

func TestPassReadsAcknowledgementsAndRefreshesCoverage(t *testing.T) {
	api := newFakeAPI()
	api.lists["/apis/apps/v1/deployments"] = `[{"metadata":{"name":"api","namespace":"shop","annotations":{"ruptura.io/acknowledged":"no limit on purpose"}}}]`
	api.forbidden["/apis/policy/v1/poddisruptionbudgets"] = true
	srv := httptest.NewServer(api)
	defer srv.Close()
	kube := NewKube(srv.URL, "", srv.Client())
	r := &Runner{Kube: kube, Store: newMemStore(), Log: nopLog{}, Now: func() time.Time { return now }}
	r.restore()
	r.discovery = Discover(context.Background(), kube, nil, "", now)
	delete(api.forbidden, "/apis/policy/v1/poddisruptionbudgets")
	api.forbidden["/api/v1/limitranges"] = true
	api.lists["/api/v1/nodes"] = `[{"metadata":{"name":"n1"}}]`

	r.Pass(context.Background())

	latest, _ := r.Latest()
	acknowledged := ""
	for _, f := range latest.Findings {
		if f.ID == "W1" && f.Workload == "shop/api" {
			acknowledged = f.AcknowledgedNote
		}
	}
	if acknowledged != "no limit on purpose" {
		data, _ := json.Marshal(latest.Findings)
		t.Fatalf("W1 of shop/api not acknowledged: %s", data)
	}
	c := latest.Coverage
	if !slices.Contains(c.Seen, "poddisruptionbudgets") || slices.Contains(c.Seen, "limitranges") || c.Nodes != 1 {
		t.Fatalf("coverage = %+v", c)
	}
	for _, g := range c.NotSeen {
		if g.What == "poddisruptionbudgets" {
			t.Fatalf("a kind read by this pass is still not seen: %+v", c.NotSeen)
		}
	}
}
