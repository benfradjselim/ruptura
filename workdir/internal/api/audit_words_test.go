package api

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// The French first page must not fall back to English for what the engine says
// about a workload.
func TestEngineFailures_AreTranslatedOnTheFirstPage(t *testing.T) {
	estimate := func(mode failuremodes.Mode, reason string) *failuremodes.Estimate {
		return &failuremodes.Estimate{Mode: mode, Reason: reason, Pod: "shop/api-1", Version: "v2", PreviousVersion: "v1", Usage: 2, Siblings: 2, Failures: 4, Interval: time.Hour}
	}
	tests := []struct {
		name      string
		estimate  *failuremodes.Estimate
		crashLoop bool
	}{
		{"crash loop", nil, true},
		{"saturation", estimate(failuremodes.ModeSaturation, ""), false},
		{"throttling", estimate(failuremodes.ModeCPUThrottling, ""), false},
		{"startup", estimate(failuremodes.ModeStartupStuck, "ImagePull"), false},
		{"replicas", estimate(failuremodes.ModeReplicasUnavailable, ""), false},
		{"replicas unscheduled", estimate(failuremodes.ModeReplicasUnavailable, "FailedScheduling"), false},
		{"recurrent", estimate(failuremodes.ModeRecurrentFailure, ""), false},
		{"recurrent out of memory", estimate(failuremodes.ModeRecurrentFailure, failuremodes.OOMReason), false},
		{"rollout", estimate(failuremodes.ModeRolloutStuck, ""), false},
		{"divergence", estimate(failuremodes.ModeReplicaDivergence, ""), false},
		{"regression", estimate(failuremodes.ModeReleaseRegression, ""), false},
		{"out of memory", estimate(failuremodes.ModeOOMKilled, ""), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			f := failureResult("shop/Deployment/api", "critical", tt.estimate, tt.crashLoop)
			report := audit.Report{GeneratedAt: time.Now(), Ongoing: []audit.Ongoing{{Card: f.FailureMode, Level: "workload", Target: "shop/api", Workload: "shop/api", Kind: "detected", Evidence: f.Evidence, Action: f.RecommendedAction}}}

			// Act
			english, french := audit.Page(report, audit.LangEnglish).Actions[0], audit.Page(report, audit.LangFrench).Actions[0]

			// Assert
			if english.Action == french.Action {
				t.Errorf("action not translated: %q", french.Action)
			}
			if english.Evidence == french.Evidence {
				t.Errorf("evidence not translated: %q", french.Evidence)
			}
		})
	}
}
