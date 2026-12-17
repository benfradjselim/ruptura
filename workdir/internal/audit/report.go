package audit

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// predictedWithin is how late after a risk's deadline a failure still counts
// as predicted.
const predictedWithin = 24 * time.Hour

var levelRank = map[string]int{LevelWorkload: 0, LevelNode: 1, LevelNamespace: 2, LevelCluster: 3}

// Prediction is a ready risk remembered across reports, to score outcomes.
type Prediction struct {
	Key       string    `json:"key"`
	ID        string    `json:"id"`
	Target    string    `json:"target"`
	FirstSeen time.Time `json:"firstSeen"`
	Deadline  time.Time `json:"deadline"`
	Late      time.Time `json:"late"`
	Scored    bool      `json:"scored,omitempty"`
}

// Ledger holds the predictions and the failures already scored.
type Ledger struct {
	Predictions map[string]Prediction `json:"predictions"`
	Scored      map[string]time.Time  `json:"scored"`
}

// NewLedger returns an empty ledger.
func NewLedger() Ledger {
	return Ledger{Predictions: map[string]Prediction{}, Scored: map[string]time.Time{}}
}

// Input is what one report is built from.
type Input struct {
	ID       string
	Type     string
	Now      time.Time
	Coverage Coverage
	Ongoing  []Ongoing
	Risks    []Risk
	Findings []Risk
	Previous *Report
	// PreviousPass is the report of the pass before, written or not.
	PreviousPass *Report
}

// Build assembles a report, compares it with the previous one and scores
// outcomes against the ledger. It returns the report and the new ledger; the
// ledger passed in is not changed.
func Build(in Input, ledger Ledger) (Report, Ledger) {
	risks := sortRisks(in.Risks)
	findings := sortRisks(in.Findings)
	ongoing := append([]Ongoing(nil), in.Ongoing...)
	sort.SliceStable(ongoing, func(i, j int) bool {
		if levelRank[ongoing[i].Level] != levelRank[ongoing[j].Level] {
			return levelRank[ongoing[i].Level] < levelRank[ongoing[j].Level]
		}
		return ongoing[i].Target < ongoing[j].Target
	})
	coverage := in.Coverage
	coverage.CalibratedPercent, coverage.Calibration = calibratedShare(risks)
	report := Report{
		ID: in.ID, Type: in.Type, GeneratedAt: in.Now, Coverage: coverage,
		HistoryDepth: Duration(maxHistory(risks)),
		Ongoing:      ongoing, Risks: risks, Findings: findings,
		Changes: diff(in.Previous, in.PreviousPass, risks, findings, ongoing),
	}
	report.Outcomes, ledger = score(in.Now, risks, ongoing, ledger)
	return report, ledger
}

func sortRisks(in []Risk) []Risk {
	out := append([]Risk(nil), in...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if levelRank[a.Level] != levelRank[b.Level] {
			return levelRank[a.Level] < levelRank[b.Level]
		}
		switch {
		case a.Deadline != nil && b.Deadline != nil && !a.Deadline.Equal(*b.Deadline):
			return a.Deadline.Before(*b.Deadline)
		case a.Deadline != nil && b.Deadline == nil:
			return true
		case a.Deadline == nil && b.Deadline != nil:
			return false
		}
		return a.Key() < b.Key()
	})
	return out
}

func calibratedShare(risks []Risk) (int, string) {
	if len(risks) == 0 {
		return 100, "no deadline risk to calibrate"
	}
	ready := 0
	for _, r := range risks {
		if r.Calibration == Ready {
			ready++
		}
	}
	share := ready * 100 / len(risks)
	if share == 100 {
		return share, "calibrated: every target has enough history"
	}
	return share, fmt.Sprintf("calibrating: %d %% of targets have enough history", share)
}

func maxHistory(risks []Risk) time.Duration {
	var out time.Duration
	for _, r := range risks {
		if time.Duration(r.History) > out {
			out = time.Duration(r.History)
		}
	}
	return out
}

// diff compares with the last written report. A risk also counts as
// calibrated when it was calibrating at the previous pass, so a risk born
// after the last written report still shows its switch to ready.
func diff(prev, prevPass *Report, risks, findings []Risk, ongoing []Ongoing) Changes {
	changes := Changes{New: []string{}, Resolved: []string{}, StillOpen: []string{}, Calibrated: []string{}}
	now := map[string]string{}
	for _, r := range append(append([]Risk(nil), risks...), findings...) {
		now[r.Key()] = r.Calibration
	}
	for _, o := range ongoing {
		now[o.Key()] = ""
	}
	before := calibrations(prev)
	if prev != nil {
		changes.Previous = prev.ID
		for _, o := range prev.Ongoing {
			before[o.Key()] = ""
		}
	}
	lastPass := calibrations(prevPass)
	for _, key := range sortedKeys(now) {
		state, seen := before[key]
		switch {
		case !seen:
			changes.New = append(changes.New, key)
			if lastPass[key] == Calibrating && now[key] == Ready {
				changes.Calibrated = append(changes.Calibrated, key)
			}
		case now[key] == Ready && (state == Calibrating || lastPass[key] == Calibrating):
			changes.Calibrated = append(changes.Calibrated, key)
		default:
			changes.StillOpen = append(changes.StillOpen, key)
		}
	}
	for _, key := range sortedKeys(before) {
		if _, open := now[key]; !open {
			changes.Resolved = append(changes.Resolved, key)
		}
	}
	return changes
}

// calibrations maps each risk and finding of a report to its calibration.
func calibrations(r *Report) map[string]string {
	out := map[string]string{}
	if r == nil {
		return out
	}
	for _, x := range append(append([]Risk(nil), r.Risks...), r.Findings...) {
		out[x.Key()] = x.Calibration
	}
	return out
}

// score records new ready risks and checks ongoing failures against them.
func score(now time.Time, risks []Risk, ongoing []Ongoing, in Ledger) (Outcomes, Ledger) {
	ledger := NewLedger()
	for k, v := range in.Predictions {
		ledger.Predictions[k] = v
	}
	for k, v := range in.Scored {
		ledger.Scored[k] = v
	}
	for _, r := range risks {
		if r.Calibration != Ready || r.Deadline == nil {
			continue
		}
		// A risk already announced keeps its first date until it is scored;
		// once scored, a new announcement starts a new prediction.
		if p, known := ledger.Predictions[r.Key()]; known && !p.Scored {
			continue
		}
		late := *r.Deadline
		if r.DeadlineMax != nil {
			late = *r.DeadlineMax
		}
		ledger.Predictions[r.Key()] = Prediction{Key: r.Key(), ID: r.ID, Target: r.Target, FirstSeen: now, Deadline: *r.Deadline, Late: late}
	}
	// A failure is scored once while it lasts; once it is gone, a recurrence
	// is a new failure.
	open := map[string]bool{}
	for _, o := range ongoing {
		open[o.Key()] = true
	}
	for key := range ledger.Scored {
		if !open[key] {
			delete(ledger.Scored, key)
		}
	}
	var out Outcomes
	for _, o := range ongoing {
		family := familyOfCard(o.Card)
		if family == "" {
			continue
		}
		if _, done := ledger.Scored[o.Key()]; done {
			continue
		}
		ledger.Scored[o.Key()] = now
		if p, ok := matchPrediction(ledger, family, o.Target, now); ok {
			p.Scored = true
			ledger.Predictions[p.Key] = p
			out.Items = append(out.Items, Outcome{Key: o.Key(), Result: OutcomePredicted, At: now, LeadMin: int(now.Sub(p.FirstSeen).Minutes())})
			continue
		}
		out.Items = append(out.Items, Outcome{Key: o.Key(), Result: OutcomeMissed, At: now})
	}
	for key, p := range ledger.Predictions {
		if !p.Scored && now.After(p.Late.Add(predictedWithin)) {
			p.Scored = true
			ledger.Predictions[key] = p
			out.Items = append(out.Items, Outcome{Key: key, Result: OutcomeNotHappened, At: now})
		}
	}
	for _, item := range out.Items {
		switch item.Result {
		case OutcomePredicted:
			out.Predicted++
		case OutcomeMissed:
			out.Missed++
		case OutcomeNotHappened:
			out.NotHappened++
		}
	}
	sort.Slice(out.Items, func(i, j int) bool { return out.Items[i].Key < out.Items[j].Key })
	return out, ledger
}

func matchPrediction(ledger Ledger, family, target string, now time.Time) (Prediction, bool) {
	for _, key := range sortedKeys(ledger.Predictions) {
		p := ledger.Predictions[key]
		if p.Scored || familyOfRisk(p.ID) != family || now.After(p.Late.Add(predictedWithin)) {
			continue
		}
		if strings.Contains(p.Target, target) || strings.Contains(target, p.Target) {
			return p, true
		}
	}
	return Prediction{}, false
}

// Families tie a detected failure to the risks that should have announced it.
// Failures of other families are detect-only and never count as missed.
func familyOfRisk(id string) string {
	switch id {
	case "W1", "W2", "W3":
		return "memory"
	case "N1":
		return "disk"
	case "NS1":
		return "quota"
	}
	return ""
}

func familyOfCard(card string) string {
	c := strings.ToLower(card)
	switch {
	case strings.Contains(c, "oom") || strings.Contains(c, "memory"):
		return "memory"
	case strings.Contains(c, "filesystem") || strings.Contains(c, "disk"):
		return "disk"
	case strings.Contains(c, "quota"):
		return "quota"
	}
	return ""
}
