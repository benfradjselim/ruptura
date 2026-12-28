package audit

import (
	"cmp"
	"fmt"
	"sort"
	"time"
)

var levelRank = map[string]int{LevelWorkload: 0, LevelNode: 1, LevelNamespace: 2, LevelCluster: 3}

// Input is what one report is built from.
type Input struct {
	ID       string
	Type     string
	Now      time.Time
	Coverage Coverage
	Ongoing  []Ongoing
	Risks    []Risk
	Findings []Risk
	// Cluster is what the pass read, to back the advice with real names.
	Cluster   Cluster
	Impacts   Impacts
	Incidents Incidents
	Previous  *Report
	// PreviousPass is the report of the pass before, written or not.
	PreviousPass *Report
	// OOMKills is the last OOM kill of each workload.
	OOMKills map[string]time.Time
	// SelfNamespace is the namespace the engine runs in.
	SelfNamespace string
	// Lang is the language of the first page, English when empty.
	Lang string
	// Incomplete marks a pass that could not read every failure.
	Incomplete bool
}

// Build assembles a report, compares it with the previous one and scores
// outcomes against the ledger. It returns the report and the new ledger; the
// ledger passed in is not changed.
func Build(in Input, ledger Ledger) (Report, Ledger) {
	risks := sortRisks(groupRisks(in.Risks))
	findings := sortRisks(in.Findings)
	ongoing := groupOngoing(in.Ongoing)
	sort.SliceStable(ongoing, func(i, j int) bool {
		if levelRank[ongoing[i].Level] != levelRank[ongoing[j].Level] {
			return levelRank[ongoing[i].Level] < levelRank[ongoing[j].Level]
		}
		return ongoing[i].Target < ongoing[j].Target
	})
	coverage := in.Coverage
	coverage.CalibratedPercent, coverage.Calibration = calibratedShare(risks)
	report := Report{
		SchemaVersion: SchemaVersion, ID: in.ID, Type: in.Type, GeneratedAt: in.Now, Coverage: coverage,
		HistoryDepth: Duration(in.Cluster.Series.covered()),
		Ongoing:      ongoing, Risks: risks, Findings: findings, Incidents: in.Incidents,
		Changes: diff(in.Previous, in.PreviousPass, risks, findings, ongoing),
	}
	report.Outcomes, ledger = score(in, risks, in.scored(), ledger)
	advice := newAdviser(in, risks, ongoing)
	report.Risks, report.Findings, report.Ongoing = advice.risks(risks), advice.risks(findings), advice.ongoing(ongoing)
	report.Risks, report.Findings, report.Ongoing = in.Impacts.risks(report.Risks), in.Impacts.risks(report.Findings), in.Impacts.ongoing(report.Ongoing)
	report = acknowledge(withScope(report), in.Cluster.Acknowledged)
	report = splitBlocks(report, in.SelfNamespace)
	report.FirstPage.Forecasts = ledger.forecasts(in.Now)
	report.FirstPage = Page(report, cmp.Or(in.Lang, LangEnglish))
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

// diff compares with the last written report. A risk also counts as
// calibrated when it was calibrating at the previous pass, so a risk born
// after the last written report still shows its switch to ready.
func diff(prev, prevPass *Report, risks, findings []Risk, ongoing []Ongoing) Changes {
	changes := Changes{New: []string{}, Resolved: []string{}, StillOpen: []string{}, Calibrated: []string{}}
	now := map[string]string{}
	for _, r := range append(append([]Risk(nil), risks...), findings...) {
		for _, key := range r.keys() {
			now[key] = r.Calibration
		}
	}
	for _, o := range ongoing {
		for _, key := range o.keys() {
			now[key] = ""
		}
	}
	before := calibrations(prev)
	if prev != nil {
		changes.Previous = prev.ID
		for _, o := range prev.allOngoing() {
			for _, key := range o.keys() {
				before[key] = ""
			}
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
	for _, x := range r.allRisks() {
		for _, key := range x.keys() {
			out[key] = x.Calibration
		}
	}
	return out
}
