// Package audit builds the predictive audit report: ongoing failures, risks
// with a deadline computed on real data, and configuration findings, with what
// Ruptura sees of the cluster and how much history backs each deadline.
package audit

import "time"

// Report types.
const (
	TypeInitial = "initial"
	TypeDaily   = "daily"
	TypeWeekly  = "weekly"
	// TypeAuditPass marks a pass served by the API and never written as a
	// RupturaReport.
	TypeAuditPass = "audit-pass"
)

// Calibration states of a deadline risk.
const (
	Calibrating = "calibrating"
	Ready       = "ready"
)

// Confidence levels, from the history depth behind a deadline.
const (
	ConfidenceLow    = "low"
	ConfidenceMedium = "medium"
	ConfidenceHigh   = "high"
)

// Severities.
const (
	SeverityCritical = "critical"
	SeverityWarning  = "warning"
	SeverityInfo     = "info"
)

// Levels, as in RupturaInstance.
const (
	LevelWorkload  = "workload"
	LevelNode      = "node"
	LevelNamespace = "namespace"
	LevelCluster   = "cluster"
)

// Evidence is one query and the value it returned.
type Evidence struct {
	Query string `json:"query,omitempty"`
	Value string `json:"value"`
}

// Risk is one entry of the report. A risk with a deadline has Deadline set
// once it is calibrated; a finding never has one.
type Risk struct {
	ID          string     `json:"id"`
	Level       string     `json:"level"`
	Target      string     `json:"target"`
	Card        string     `json:"card"`
	Severity    string     `json:"severity"`
	Summary     string     `json:"summary"`
	Deadline    *time.Time `json:"deadline,omitempty"`
	DeadlineMin *time.Time `json:"deadlineEarly,omitempty"`
	DeadlineMax *time.Time `json:"deadlineLate,omitempty"`
	Confidence  string     `json:"confidence,omitempty"`
	Calibration string     `json:"calibration,omitempty"`
	ReadyAt     *time.Time `json:"readyAt,omitempty"`
	History     Duration   `json:"history,omitempty"`
	Evidence    []Evidence `json:"evidence,omitempty"`
	Action      string     `json:"action"`
	Exposed     []string   `json:"exposed,omitempty"`
}

// Key identifies a risk across reports.
func (r Risk) Key() string { return r.ID + "|" + r.Target }

// Ongoing is a failure the engine detects now.
type Ongoing struct {
	Card     string   `json:"card"`
	Level    string   `json:"level"`
	Target   string   `json:"target"`
	Kind     string   `json:"kind"`
	State    string   `json:"state,omitempty"`
	Action   string   `json:"action"`
	Evidence []string `json:"evidence,omitempty"`
	Impact   []string `json:"impact,omitempty"`
	// Forgotten marks a failure that has lasted more than a day.
	Forgotten bool `json:"forgotten,omitempty"`
}

// Key identifies an ongoing failure across reports.
func (o Ongoing) Key() string { return o.Card + "|" + o.Target }

// Gap is something Ruptura does not see, and why.
type Gap struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}

// Coverage says what the audit sees.
type Coverage struct {
	Platform          string   `json:"platform"`
	Version           string   `json:"version,omitempty"`
	Nodes             int      `json:"nodes"`
	Prometheus        string   `json:"prometheus,omitempty"`
	Retention         string   `json:"retention,omitempty"`
	Seen              []string `json:"seen"`
	NotSeen           []Gap    `json:"notSeen"`
	CalibratedPercent int      `json:"calibratedPercent"`
	Calibration       string   `json:"calibration"`
}

// Changes compares a report with the previous one.
type Changes struct {
	Previous   string   `json:"previous,omitempty"`
	New        []string `json:"new"`
	Resolved   []string `json:"resolved"`
	StillOpen  []string `json:"stillOpen"`
	Calibrated []string `json:"calibrated"`
}

// Empty reports whether nothing changed.
func (c Changes) Empty() bool {
	return len(c.New) == 0 && len(c.Resolved) == 0 && len(c.Calibrated) == 0
}

// Outcome is one failure checked against earlier reports.
type Outcome struct {
	Key     string    `json:"key"`
	Result  string    `json:"result"`
	At      time.Time `json:"at"`
	LeadMin int       `json:"leadMinutes,omitempty"`
}

// Outcome results.
const (
	OutcomePredicted   = "predicted"
	OutcomeMissed      = "missed"
	OutcomeNotHappened = "notHappened"
)

// Outcomes is the predicted, happened, missed balance.
type Outcomes struct {
	Predicted   int       `json:"predicted"`
	Missed      int       `json:"missed"`
	NotHappened int       `json:"notHappened"`
	Items       []Outcome `json:"items,omitempty"`
}

// Report is a full predictive audit report.
type Report struct {
	ID           string    `json:"id"`
	Type         string    `json:"type"`
	GeneratedAt  time.Time `json:"generatedAt"`
	Coverage     Coverage  `json:"coverage"`
	HistoryDepth Duration  `json:"historyDepth"`
	Ongoing      []Ongoing `json:"ongoing"`
	Risks        []Risk    `json:"risks"`
	Findings     []Risk    `json:"findings"`
	Changes      Changes   `json:"changes"`
	Outcomes     Outcomes  `json:"outcomes"`
}
