package main

import (
	"context"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/api"
	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/callgraph"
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
