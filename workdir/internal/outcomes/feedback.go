package outcomes

import (
	"errors"
	"fmt"
	"time"
)

// Verdicts a person can give on an alert.
const (
	VerdictConfirm = "confirm"
	VerdictReject  = "reject"
)

// FeedbackSourceAPI marks feedback given through the engine API, the only
// write path: the MCP server stays read-only.
const FeedbackSourceAPI = "api"

// MaxFeedbackReason is the longest reason kept with a verdict, in bytes.
const MaxFeedbackReason = 1024

// Feedback is a person's verdict on an alert. There is one per alert: a new
// verdict replaces the earlier one. There is no user identity yet (one API
// key), so the source, time and reason are what is kept.
type Feedback struct {
	AlertID string    `json:"alertId"`
	Verdict string    `json:"verdict"`
	Reason  string    `json:"reason,omitempty"`
	Source  string    `json:"source"`
	At      time.Time `json:"at"`
}

// Validate reports why f cannot be stored, or nil.
func (f Feedback) Validate() error {
	if f.AlertID == "" {
		return errors.New("alert id is missing")
	}
	if f.Verdict != VerdictConfirm && f.Verdict != VerdictReject {
		return fmt.Errorf("verdict must be %q or %q", VerdictConfirm, VerdictReject)
	}
	if len(f.Reason) > MaxFeedbackReason {
		return fmt.Errorf("reason is longer than %d bytes", MaxFeedbackReason)
	}
	return nil
}

// WithFeedback returns s with the verdicts on the alerts first seen in
// [from, to] counted; s itself is not changed.
func WithFeedback(s Summary, alerts []Alert, feedback []Feedback, from, to time.Time) Summary {
	inWindow := make(map[string]bool, len(alerts))
	for _, a := range alerts {
		if !a.FirstSeen.Before(from) && !a.FirstSeen.After(to) {
			inWindow[a.ID] = true
		}
	}
	for _, f := range feedback {
		if !inWindow[f.AlertID] {
			continue
		}
		switch f.Verdict {
		case VerdictConfirm:
			s.Confirmed++
		case VerdictReject:
			s.Rejected++
		}
	}
	return s
}
