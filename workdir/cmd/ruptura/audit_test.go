package main

import (
	"context"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/api"
	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/callgraph"
	"github.com/benfradjselim/ruptura/internal/storage"
)

func TestEngineToAudit(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	failures := []*api.FailureResult{
		{FailureMode: "crash_loop", Kind: "detected", Level: "workload", Target: "a/web", RecommendedAction: "read logs"},
		{FailureMode: "oom_killed", Kind: "predicted", Level: "workload", Target: "a/leak-pod", Workload: "a/Deployment/leak", ETASeconds: 600, ETAEarlySeconds: 300, ETALateSeconds: 900, Confidence: 0.95},
		{FailureMode: "saturation", Kind: "predicted", Level: "workload", Target: "a/zero"},
	}

	ongoing, risks := engineToAudit(failures, now)

	if len(ongoing) != 2 || ongoing[0].Card != "crash_loop" || ongoing[0].Action != "read logs" {
		t.Fatalf("ongoing = %+v", ongoing)
	}
	if len(risks) != 1 || !risks[0].Deadline.Equal(now.Add(10*time.Minute)) || risks[0].Confidence != audit.ConfidenceHigh || risks[0].Calibration != audit.Ready {
		t.Fatalf("risks = %+v", risks)
	}
	if risks[0].Workload != "a/leak" || !risks[0].DeadlineMin.Equal(now.Add(5*time.Minute)) || !risks[0].DeadlineMax.Equal(now.Add(15*time.Minute)) {
		t.Fatalf("workload %s, window %v to %v", risks[0].Workload, risks[0].DeadlineMin, risks[0].DeadlineMax)
	}
	if liveConfidence(0.75) != audit.ConfidenceMedium || liveConfidence(0.1) != audit.ConfidenceLow {
		t.Fatal("liveConfidence")
	}
}

func TestImpactSource(t *testing.T) {
	workload := func(kind, name string) callgraph.Workload {
		return callgraph.Workload{Namespace: "a", Kind: kind, Name: name, Labels: map[string]string{"app": name}}
	}
	service := func(name string) callgraph.Service {
		return callgraph.Service{Namespace: "a", Name: name, Selector: map[string]string{"app": name}}
	}
	built := callgraph.Build([]callgraph.Workload{workload("Deployment", "web"), workload("Deployment", "twin"), workload("StatefulSet", "twin")},
		[]callgraph.Service{service("web"), service("twin")}, nil, nil)
	built.BuiltAt, built.Unread = time.Now(), map[string]string{"routes": "status 403"}

	tests := []struct {
		name  string
		graph func() callgraph.Graph
		gap   string
		web   int
	}{
		{"built", func() callgraph.Graph { return built }, "impact: routes", 1},
		{"never built", func() callgraph.Graph { return callgraph.Graph{} }, "impact", 0},
		{"disabled", nil, "impact", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			impacts, gaps := impactSource(tt.graph, time.Millisecond)(context.Background())

			if len(gaps) != 1 || gaps[0].What != tt.gap {
				t.Errorf("gaps = %+v, want %s", gaps, tt.gap)
			}
			if len(impacts["a/web"]) != tt.web || len(impacts["a/twin"]) != 0 {
				t.Errorf("impacts = %v", impacts)
			}
		})
	}
}

func TestReportLang(t *testing.T) {
	for set, want := range map[string]string{"": audit.LangEnglish, "en": audit.LangEnglish, "fr": audit.LangFrench, "de": audit.LangEnglish} {
		t.Setenv(reportLangEnv, set)

		if got := reportLang(); got != want {
			t.Errorf("%s=%q gives %q, want %q", reportLangEnv, set, got, want)
		}
	}
}

func TestReportScope(t *testing.T) {
	t.Setenv("RUPTURA_NAMESPACE_SELECTOR", "team=a")
	t.Setenv("RUPTURA_LEVEL_SELECTOR", "tier=gold")
	for set, want := range map[string]string{"": audit.ReportCluster, "cluster": audit.ReportCluster, "node": audit.ReportNode, "namespace": audit.ReportNamespace, "galaxy": audit.ReportCluster} {
		t.Setenv(levelScopeEnv, set)

		got := reportScope()

		if got.Level != want || got.Namespaces["team"] != "a" || got.Workloads["tier"] != "gold" {
			t.Errorf("%s=%q gives %+v, want level %q and both selectors", levelScopeEnv, set, got, want)
		}
	}
}

// Without a report nothing is read for one: no pass runs, no RupturaReport is
// written, and the reports written before stay readable.
func TestStartAudit_NothingRunsAtWorkloadScope(t *testing.T) {
	store, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.PutAuditReport(time.Now(), "daily-20261217-1200", []byte(`{"id":"daily-20261217-1200"}`)); err != nil {
		t.Fatal(err)
	}
	for _, scope := range []string{"pod", "workload"} {
		t.Setenv(levelScopeEnv, scope)
		read := func() []*api.FailureResult {
			t.Errorf("%s: the failures were read for an audit", scope)
			return nil
		}

		got := startAudit(context.Background(), store, read, nil, nil)

		if got == nil || got.runner != nil {
			t.Fatalf("%s: audit = %+v, want stored reports without a runner", scope, got)
		}
		if _, ok := got.Latest(); ok {
			t.Errorf("%s: there is a latest report", scope)
		}
		if _, ok, err := got.AuditReport("daily-20261217-1200"); !ok || err != nil {
			t.Errorf("%s: the report written before is lost: %v", scope, err)
		}
	}
}
