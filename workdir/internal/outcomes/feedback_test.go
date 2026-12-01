package outcomes

import (
	"testing"
	"time"
)

func TestValidateFeedback(t *testing.T) {
	long := make([]byte, MaxFeedbackReason+1)
	for i := range long {
		long[i] = 'x'
	}
	for _, tc := range []struct {
		name string
		f    Feedback
		ok   bool
	}{
		{"confirm", Feedback{AlertID: "a", Verdict: VerdictConfirm}, true},
		{"reject with reason", Feedback{AlertID: "a", Verdict: VerdictReject, Reason: "planned load test"}, true},
		{"unknown verdict", Feedback{AlertID: "a", Verdict: "maybe"}, false},
		{"no alert", Feedback{Verdict: VerdictConfirm}, false},
		{"reason too long", Feedback{AlertID: "a", Verdict: VerdictReject, Reason: string(long)}, false},
	} {
		if err := tc.f.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

// Only feedback on alerts counted in the summary is added to it.
func TestWithFeedback(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	alerts := []Alert{{ID: "a", FirstSeen: at}, {ID: "b", FirstSeen: at}, {ID: "old", FirstSeen: at.Add(-48 * time.Hour)}}
	fb := []Feedback{{AlertID: "a", Verdict: VerdictConfirm}, {AlertID: "b", Verdict: VerdictReject}, {AlertID: "old", Verdict: VerdictReject}}
	base := Summary{Alerts: 2}
	s := WithFeedback(base, alerts, fb, at.Add(-time.Hour), at.Add(time.Hour))
	if s.Confirmed != 1 || s.Rejected != 1 || s.Alerts != 2 {
		t.Fatalf("summary = %+v", s)
	}
	if base.Confirmed != 0 {
		t.Fatal("the input summary was changed")
	}
}
