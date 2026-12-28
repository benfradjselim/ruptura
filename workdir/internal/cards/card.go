// Package cards holds the unified failure card of issue #78 (format in
// docs/CARD-FORMAT.md): the public catalog fields and, when the engine runs
// the failure, its engine rules. It loads and checks the cards kept in
// failures/ at the repository root. No binary imports it yet.
package cards

import "time"

// Card is one failure.
type Card struct {
	ID      string `yaml:"id"`
	Title   string `yaml:"title"`
	Level   string `yaml:"level"`
	Area    string `yaml:"area"`
	Symptom string `yaml:"symptom"`
	Impact  string `yaml:"impact"`
	Detect  struct {
		Inputs []string `yaml:"inputs"`
		Rule   string   `yaml:"rule"`
	} `yaml:"detect"`
	Predict struct {
		Possible  string `yaml:"possible"`
		Precursor string `yaml:"precursor"`
	} `yaml:"predict"`
	Predictability       string   `yaml:"predictability"`
	PredictabilityReason string   `yaml:"predictability_reason"`
	PropagatesTo         []string `yaml:"propagates_to"`
	Action               string   `yaml:"action"`
	Sources              []string `yaml:"sources"`
	Ruptura              struct {
		Status string `yaml:"status"`
		Mode   string `yaml:"mode"`
	} `yaml:"ruptura"`
	// Engine lists the rules the engine evaluates for the card, absent when
	// the engine does not run it. Mode and level come from the card.
	Engine []EngineRule `yaml:"engine"`
	// Audit makes the card a risk of the reliability audit, absent otherwise.
	Audit *Audit `yaml:"audit"`
}

// Audit is the reliability audit block of a card: the configuration or state
// that makes the failure a risk, and how its deadline is computed. The
// computation itself lives in the engine, one tested function per Deadline.
type Audit struct {
	// ID is the stable risk id in reports, such as N1.
	ID string `yaml:"id"`
	// Kind is deadline (a date computed on data) or finding (configuration,
	// no date).
	Kind      string `yaml:"kind"`
	Condition string `yaml:"condition"`
	// Deadline is trend_to_limit, peak_vs_limit or none.
	Deadline string `yaml:"deadline"`
	// MinHistory is the history a target needs before a deadline is shown;
	// below it the risk is calibrating.
	MinHistory time.Duration `yaml:"minHistory"`
}

// EngineRule is one rule the engine evaluates for a card.
type EngineRule struct {
	// ID is the engine rule id, kept so alert names stay stable.
	ID string `yaml:"id"`
	// Kind is detected, predicted or deadline.
	Kind   string   `yaml:"kind"`
	Target []string `yaml:"target"`
	// Usage and Capacity are the PromQL of a predicted rule: the engine
	// forecasts when usage reaches capacity.
	Usage    string `yaml:"usage"`
	Capacity string `yaml:"capacity"`
	// Value is the PromQL of a detected rule (non-zero means the failure is
	// there) or the time left of a deadline rule.
	Value   string `yaml:"value"`
	Sampled string `yaml:"sampled"`
	// ModeLabel names a label whose value picks the mode through Modes, for
	// a rule that serves several cards.
	ModeLabel  string            `yaml:"modeLabel"`
	Modes      map[string]string `yaml:"modes"`
	RaiseAfter time.Duration     `yaml:"raiseAfter"`
	ClearAfter time.Duration     `yaml:"clearAfter"`
	Horizon    time.Duration     `yaml:"horizon"`
	Severity   string            `yaml:"severity"`
	Profile    string            `yaml:"profile"`
	Unit       string            `yaml:"unit"`
	// Source names a reader outside Prometheus (logs, agent-node-pids, ...).
	Source   string  `yaml:"source"`
	Above    float64 `yaml:"above"`
	Evidence string  `yaml:"evidence"`
}
