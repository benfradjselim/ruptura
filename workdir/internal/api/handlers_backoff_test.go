package api

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

func TestFailureResult_OOMLoop(t *testing.T) {
	rhythmOOM := failuremodes.Estimate{Mode: failuremodes.ModeRecurrentFailure, ETF: 6 * time.Minute, Confidence: 0.9, Failures: 8, Interval: 11 * time.Minute, Reason: failuremodes.OOMReason}
	rhythm := failuremodes.Estimate{Mode: failuremodes.ModeRecurrentFailure, ETF: 6 * time.Minute, Confidence: 0.9, Failures: 8, Interval: 11 * time.Minute}
	oom := failuremodes.Estimate{Mode: failuremodes.ModeOOMKilled, Pod: "n/p", Confidence: 1}
	tests := []struct {
		name     string
		est      *failuremodes.Estimate
		wantMode string
		wantKind string
		wantETA  int
	}{
		{"OOM rhythm forecasts the next kill", &rhythmOOM, "recurrent_failure", failureKindPredicted, 360},
		{"OOM without rhythm is diagnosed as OOM", &oom, "oom_killed", failureKindDetected, 0},
		{"other crash loop stays a crash loop", &rhythm, failureModeCrashLoop, failureKindDetected, 0},
	}
	for _, tc := range tests {
		got := failureResult("n/Deployment/w", "critical", tc.est, true)
		if got == nil || got.FailureMode != tc.wantMode || got.Kind != tc.wantKind || got.ETASeconds != tc.wantETA {
			t.Errorf("%s: got %+v", tc.name, got)
		}
	}
	got := failureResult("n/Deployment/w", "critical", &rhythmOOM, true)
	if len(got.Evidence) != 2 || got.Evidence[1] != "Last exit was OOMKilled" || got.RecommendedAction != "Raise the memory limit or find the memory spike before the next OOM kill" {
		t.Errorf("OOM rhythm evidence %v, action %q", got.Evidence, got.RecommendedAction)
	}
}

func TestFailureResult_OOMLoopOnALeak(t *testing.T) {
	leak := failuremodes.Estimate{Mode: failuremodes.ModeSaturation, Pod: "n/p", ETF: 8 * time.Minute, Confidence: 0.9, Usage: 0.82, Failures: 8, Interval: 21 * time.Minute, Reason: failuremodes.OOMReason}

	got := failureResult("n/Deployment/w", "critical", &leak, true)

	if got == nil || got.FailureMode != "saturation" || got.Kind != failureKindPredicted || got.ETASeconds != 480 {
		t.Fatalf("got %+v, want the saturation forecast, not a crash loop", got)
	}
	if len(got.Evidence) != 2 || got.Evidence[0] != "Memory at 82% of its limit" || got.Evidence[1] != "8 OOM kills, about every 21 min" {
		t.Errorf("evidence %v", got.Evidence)
	}
	if got.RecommendedAction != "Find the leak (heap profile, recent release) or raise the memory limit before the next OOM kill" {
		t.Errorf("action %q", got.RecommendedAction)
	}
}

func TestEstimateHeadline_LeakLoopSaysWhereItsDateComesFrom(t *testing.T) {
	leak := failuremodes.Estimate{Mode: failuremodes.ModeSaturation, ETF: 8 * time.Minute, Failures: 8, Interval: 21 * time.Minute, Reason: failuremodes.OOMReason}
	byRhythm := leak
	byRhythm.ByRhythm = true
	tests := []struct {
		name string
		est  failuremodes.Estimate
		want string
	}{
		{"dated by the OOM rhythm", byRhythm, "w: next OOM in ~8 min, because it leaks memory."},
		{"dated by the saturation forecast", leak, "w keeps crashing because it leaks memory: memory limit in 8 min."},
	}
	for _, tc := range tests {
		if got := estimateHeadline("w", tc.est); got != tc.want {
			t.Errorf("%s: headline %q, want %q", tc.name, got, tc.want)
		}
	}
}

type backOffModes struct{ backOff bool }

func (b backOffModes) Worst(string, time.Time) (failuremodes.Estimate, bool) {
	return failuremodes.Estimate{}, false
}
func (b backOffModes) RecentRestarts(string, time.Time, time.Duration) int { return 0 }
func (b backOffModes) CrashBackOff(string, time.Time) bool                 { return b.backOff }

func TestStateRestarts_CrashBackOff(t *testing.T) {
	tests := []struct {
		backOff bool
		want    int
	}{
		{true, crashLoopRestartThreshold},
		{false, 0},
	}
	for _, tc := range tests {
		h := &Handlers{failureModes: backOffModes{tc.backOff}}
		if got := h.stateRestarts("n/Deployment/w", 0); got != tc.want {
			t.Errorf("back-off %v: got %d, want %d", tc.backOff, got, tc.want)
		}
	}
}
