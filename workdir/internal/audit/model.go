// Package audit builds the reliability audit report: ongoing failures, risks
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

// SchemaVersion is the version of the report format. The minor part grows when
// a field is added, the major part when one is removed or changes meaning.
const SchemaVersion = "1.1"

// Scopes: who can act on an entry. Nodes and the cluster itself are platform.
const (
	ScopePlatform = "platform"
	ScopeTenant   = "tenant"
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
	Workload    string     `json:"workload,omitempty"`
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
	Action      string     `json:"action,omitempty"`
	Advice      *Advice    `json:"advice,omitempty"`
	// Impact says who a failure hits, only from calls, Services and Routes.
	Impact       []string `json:"impact,omitempty"`
	ImpactProven bool     `json:"impactProven"`
	// Exposed are the pods a node under memory pressure evicts first.
	Exposed []string `json:"exposed,omitempty"`
	// Rules are the rules that name this workload, the one that speaks first.
	Rules []string `json:"rules,omitempty"`
	// Objects are the pods and containers behind the workload.
	Objects []string `json:"objects,omitempty"`
	Scope   string   `json:"scope"`
	Acknowledgement
}

// Key identifies a risk across reports.
func (r Risk) Key() string { return r.ID + "|" + r.Target }

// keys are the keys of every rule the risk speaks for.
func (r Risk) keys() []string {
	if len(r.Rules) == 0 {
		return []string{r.Key()}
	}
	out := make([]string, len(r.Rules))
	for i, id := range r.Rules {
		out[i] = id + "|" + r.Target
	}
	return out
}

// Ongoing is a failure the engine detects now.
type Ongoing struct {
	Card     string   `json:"card"`
	Level    string   `json:"level"`
	Target   string   `json:"target"`
	Workload string   `json:"workload,omitempty"`
	Kind     string   `json:"kind"`
	State    string   `json:"state,omitempty"`
	Action   string   `json:"action"`
	Advice   *Advice  `json:"advice,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
	// Impact says who the failure hits, only from calls, Services and Routes.
	Impact       []string `json:"impact,omitempty"`
	ImpactProven bool     `json:"impactProven"`
	// Forgotten marks a failure that has lasted more than a day.
	Forgotten bool `json:"forgotten,omitempty"`
	// Cards are every card that names this workload, the main one first.
	Cards []string `json:"cards,omitempty"`
	// Objects are the pods and containers behind the workload.
	Objects []string `json:"objects,omitempty"`
	Scope   string   `json:"scope"`
	Acknowledgement
}

// Key identifies an ongoing failure across reports.
func (o Ongoing) Key() string { return o.Card + "|" + o.Target }

// keys are the keys of every card the failure speaks for.
func (o Ongoing) keys() []string {
	if len(o.Cards) == 0 {
		return []string{o.Key()}
	}
	out := make([]string, len(o.Cards))
	for i, card := range o.Cards {
		out[i] = card + "|" + o.Target
	}
	return out
}

// Gap is something Ruptura does not see, and why.
type Gap struct {
	What   string `json:"what"`
	Reason string `json:"reason"`
}

// Coverage says what the audit sees.
type Coverage struct {
	Platform          string   `json:"platform"`
	Version           string   `json:"version,omitempty"`
	Cluster           string   `json:"cluster,omitempty"`
	Nodes             int      `json:"nodes"`
	Prometheus        string   `json:"prometheus,omitempty"`
	Retention         string   `json:"retention,omitempty"`
	Seen              []string `json:"seen"`
	NotSeen           []Gap    `json:"notSeen"`
	CalibratedPercent int      `json:"calibratedPercent"`
	Calibration       string   `json:"calibration"`
	// Scope is what the report covers, ScopeCount how many namespaces or nodes,
	// and OutsideScope what it leaves out.
	Scope        string   `json:"scope,omitempty"`
	ScopeCount   int      `json:"scopeCount,omitempty"`
	OutsideScope []string `json:"outsideScope,omitempty"`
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

// Window is the time range a prediction announced.
type Window struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

// Outcome is one failure, or one prediction, checked against the other.
type Outcome struct {
	Key string `json:"key"`
	// Workload is what failed: namespace/name, a node filesystem or a quota.
	Workload string `json:"workload"`
	Result   string `json:"result"`
	// At is when the failure happened, or when the prediction expired.
	At time.Time `json:"at"`
	// Window is the one announced; LeadTime runs from the announcement to the
	// failure.
	Window   *Window  `json:"window,omitempty"`
	LeadTime Duration `json:"leadTime,omitempty"`
	// Recurrences counts new occurrences of a failure already open that no
	// forecast announced.
	Recurrences int `json:"recurrences,omitempty"`
}

// Outcome results.
const (
	OutcomePredicted = "predicted"
	// OutcomeLate is a failure announced, but for an earlier window.
	OutcomeLate        = "late"
	OutcomeMissed      = "missed"
	OutcomeNotHappened = "notHappened"
	// OutcomeAlreadyOngoing is a failure open at the previous pass, or before
	// the first one. It is shown but not scored.
	OutcomeAlreadyOngoing = "alreadyOngoing"
)

// Outcomes is the balance of the predictions. AlreadyOngoing and Recurrences
// are out of the score.
type Outcomes struct {
	Predicted      int       `json:"predicted"`
	Late           int       `json:"late"`
	Missed         int       `json:"missed"`
	NotHappened    int       `json:"notHappened"`
	AlreadyOngoing int       `json:"alreadyOngoing"`
	Recurrences    int       `json:"recurrences"`
	Items          []Outcome `json:"items,omitempty"`
}

// Posture counts, per rule, the configuration findings on the platform. They
// carry no action: the platform sets its own limits.
type Posture struct {
	Counts map[string]int `json:"counts"`
	Items  []Risk         `json:"items"`
}

// Own is what the audit finds on Ruptura itself.
type Own struct {
	Ongoing   []Ongoing  `json:"ongoing"`
	Risks     []Risk     `json:"risks"`
	Findings  []Risk     `json:"findings"`
	Incidents []Incident `json:"incidents"`
}

// Report is a full reliability audit report.
type Report struct {
	SchemaVersion string    `json:"schemaVersion"`
	ID            string    `json:"id"`
	Type          string    `json:"type"`
	GeneratedAt   time.Time `json:"generatedAt"`
	FirstPage     FirstPage `json:"firstPage"`
	Coverage      Coverage  `json:"coverage"`
	// HistoryDepth is the longest time the samples of one series cover, holes
	// left out.
	HistoryDepth Duration  `json:"historyDepth"`
	Ongoing      []Ongoing `json:"ongoing"`
	Risks        []Risk    `json:"risks"`
	Findings     []Risk    `json:"findings"`
	Platform     Posture   `json:"platform"`
	Ruptura      Own       `json:"ruptura"`
	Incidents    Incidents `json:"incidents"`
	Changes      Changes   `json:"changes"`
	Outcomes     Outcomes  `json:"outcomes"`
	// CountsByScope counts risks and findings by scope then rule, over every
	// block. Each one stays listed.
	CountsByScope map[string]map[string]int `json:"countsByScope"`
}
