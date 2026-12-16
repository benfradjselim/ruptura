package main

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/mcpserver"
)

func TestEngineToAudit(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	failures := []mcpserver.Failure{
		{FailureMode: "crash_loop", Kind: "detected", Level: "workload", Target: "a/web", RecommendedAction: "read logs"},
		{FailureMode: "oom_killed", Kind: "predicted", Level: "workload", Target: "a/leak", ETASeconds: 600, Confidence: 0.95},
		{FailureMode: "saturation", Kind: "predicted", Level: "workload", Target: "a/zero"},
	}

	ongoing, risks := engineToAudit(failures, now)

	if len(ongoing) != 2 || ongoing[0].Card != "crash_loop" || ongoing[0].Action != "read logs" {
		t.Fatalf("ongoing = %+v", ongoing)
	}
	if len(risks) != 1 || !risks[0].Deadline.Equal(now.Add(10*time.Minute)) || risks[0].Confidence != audit.ConfidenceHigh || risks[0].Calibration != audit.Ready {
		t.Fatalf("risks = %+v", risks)
	}
	if liveConfidence(0.75) != audit.ConfidenceMedium || liveConfidence(0.1) != audit.ConfidenceLow {
		t.Fatal("liveConfidence")
	}
}
