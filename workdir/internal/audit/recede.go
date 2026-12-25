package audit

import (
	"slices"
	"strings"
	"time"
)

// maxRecede is the share of the time between two passes a deadline may move
// later before it is withdrawn. A real trend keeps its deadline in place; a
// trend that stopped keeps a deadline about the same distance ahead, so the
// deadline moves later by about the whole interval.
const maxRecede = 0.5

// notSteady ends the evidence that tells why a deadline was withdrawn.
const notSteady = ": the trend is not steady, no date shown"

// receded reports whether the deadline of a risk was withdrawn at this pass.
func receded(r Risk) bool {
	return slices.ContainsFunc(r.Evidence, func(e Evidence) bool { return strings.HasSuffix(e.Value, notSteady) })
}

// holdReceding withdraws the deadline of each risk whose deadline moved later
// than the one computed at the previous pass by more than maxRecede of the time
// since that pass: such a risk goes back to calibrating, with no date. It
// returns new risks, and the deadlines computed now, shown or withdrawn, for
// the next pass to compare with. Risks gone since the last pass are forgotten.
func holdReceding(risks []Risk, last map[string]time.Time, lastPass, now time.Time) ([]Risk, map[string]time.Time) {
	out := make([]Risk, len(risks))
	seen := make(map[string]time.Time, len(risks))
	allowed := time.Duration(float64(now.Sub(lastPass)) * maxRecede)
	for i, r := range risks {
		out[i] = r
		if r.Deadline == nil {
			continue
		}
		seen[r.Key()] = *r.Deadline
		before, known := last[r.Key()]
		if !known || r.Deadline.Sub(before) <= allowed {
			continue
		}
		out[i] = withdrawn(r, r.Deadline.Sub(before), now)
	}
	return out, seen
}

// withdrawn is r without its deadline, calibrating until the next pass.
func withdrawn(r Risk, moved time.Duration, now time.Time) Risk {
	ready := now.Add(PassInterval)
	r.Deadline, r.DeadlineMin, r.DeadlineMax = nil, nil, nil
	r.Calibration, r.ReadyAt = Calibrating, &ready
	r.Severity, r.Confidence = SeverityInfo, ConfidenceLow
	evidence := make([]Evidence, 0, len(r.Evidence)+1)
	evidence = append(evidence, r.Evidence...)
	r.Evidence = append(evidence, Evidence{Value: "deadline moved " + Human(moved) + " later since the last pass" + notSteady})
	return r
}
