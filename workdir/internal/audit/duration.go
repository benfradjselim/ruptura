package audit

import (
	"encoding/json"
	"fmt"
	"time"
)

// Duration is a time.Duration written as text, such as "36h0m0s", in reports.
type Duration time.Duration

// MarshalJSON writes the duration as text.
func (d Duration) MarshalJSON() ([]byte, error) {
	return json.Marshal(time.Duration(d).Round(time.Second).String())
}

// UnmarshalJSON reads a duration written as text.
func (d *Duration) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return fmt.Errorf("audit: duration: %w", err)
	}
	parsed, err := time.ParseDuration(s)
	if err != nil {
		return fmt.Errorf("audit: duration %q: %w", s, err)
	}
	*d = Duration(parsed)
	return nil
}

// Human writes a duration in days or hours, for reports read by people.
func Human(d time.Duration) string {
	switch {
	case d >= 48*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24+0.5))
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()+0.5))
	case d < 90*time.Second:
		return "1 minute"
	default:
		return fmt.Sprintf("%d minutes", int(d.Minutes()+0.5))
	}
}
