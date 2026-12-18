package audit

import (
	"testing"
	"time"
)

func deadlineRisk(id string, at time.Time) Risk {
	d := at
	return Risk{ID: id, Target: "t", Calibration: Ready, Severity: SeverityCritical, Confidence: ConfidenceMedium, Deadline: &d, DeadlineMin: &d, DeadlineMax: &d}
}

func TestHoldRecedingWithdrawsAReceedingDeadline(t *testing.T) {
	prevPass := now.Add(-PassInterval)
	// Run B2 NS1: the deadline moved about 16 minutes later at each 15 minute pass.
	last := map[string]time.Time{"NS1|t": now.Add(40 * time.Minute)}
	risks := []Risk{deadlineRisk("NS1", now.Add(56*time.Minute))}

	got, seen := holdReceding(risks, last, prevPass, now)

	if got[0].Deadline != nil || got[0].DeadlineMin != nil || got[0].DeadlineMax != nil {
		t.Fatalf("want no deadline on a receding risk, got %v", got[0].Deadline)
	}
	if got[0].Calibration != Calibrating || got[0].ReadyAt == nil || !got[0].ReadyAt.After(now) {
		t.Fatalf("want calibrating with a future readyAt, got %s %v", got[0].Calibration, got[0].ReadyAt)
	}
	if got[0].Severity != SeverityInfo || got[0].Confidence != ConfidenceLow {
		t.Fatalf("want info and low confidence, got %s %s", got[0].Severity, got[0].Confidence)
	}
	if !seen["NS1|t"].Equal(now.Add(56 * time.Minute)) {
		t.Fatalf("the computed deadline must be remembered, got %v", seen["NS1|t"])
	}
	if risks[0].Deadline == nil {
		t.Fatal("the input risks must not be changed")
	}
}

func TestHoldRecedingKeepsSteadyAndFirstDeadlines(t *testing.T) {
	prevPass := now.Add(-PassInterval)
	tests := []struct {
		name string
		last map[string]time.Time
		at   time.Time
	}{
		{"first pass", map[string]time.Time{}, now.Add(time.Hour)},
		{"same deadline", map[string]time.Time{"N1|t": now.Add(time.Hour)}, now.Add(time.Hour)},
		{"earlier deadline", map[string]time.Time{"N1|t": now.Add(time.Hour)}, now.Add(50 * time.Minute)},
		{"later by less than half the pass", map[string]time.Time{"N1|t": now.Add(time.Hour)}, now.Add(time.Hour + 7*time.Minute)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := holdReceding([]Risk{deadlineRisk("N1", tt.at)}, tt.last, prevPass, now)

			if got[0].Deadline == nil || got[0].Calibration != Ready {
				t.Fatalf("want the deadline kept, got %s %v", got[0].Calibration, got[0].Deadline)
			}
		})
	}
}

func TestHoldRecedingForgetsRisksThatAreGone(t *testing.T) {
	last := map[string]time.Time{"N1|gone": now.Add(time.Hour)}

	_, seen := holdReceding(nil, last, now.Add(-PassInterval), now)

	if len(seen) != 0 {
		t.Fatalf("want no memory of absent risks, got %v", seen)
	}
}
