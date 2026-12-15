// Package sources collects workload signals from Prometheus-compatible APIs.
package sources

import (
	_ "embed"
	"fmt"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

//go:embed catalog.yaml
var catalogYAML []byte

// Signal describes one signal and the PromQL queries that produce it.
type Signal struct {
	Name     string `yaml:"name"`
	Mode     string `yaml:"mode"`
	Usage    string `yaml:"usage"`
	Capacity string `yaml:"capacity"`
	Restarts string `yaml:"restarts"`
	// Sampled, when set, gives the scrape time of each usage reading, the
	// oldest of the series it sums: an aggregated instant query is stamped
	// with the time it is evaluated, and a dead container's last scrape stays
	// in the sum until it goes stale.
	Sampled string `yaml:"sampled"`
}

// Input profiles, from the narrowest to the widest.
const (
	ProfileMinimal  = "minimal"
	ProfileStandard = "standard"
	// ProfileNode adds the node agent's readings to the standard profile.
	ProfileNode = "node"
	// ProfileDeepAlias is the former name of ProfileNode, still accepted from
	// instances written for operator 1.5.0.
	ProfileDeepAlias = "deep"
)

// profileRank orders the profiles: a wider one keeps the narrower ones.
var profileRank = map[string]int{ProfileMinimal: 1, ProfileStandard: 2, ProfileNode: 3, ProfileDeepAlias: 3}

// Role is one measure with a meaning, independent of the metric that provides it.
type Role struct {
	Name    string `yaml:"name"`
	Level   string `yaml:"level"`
	Profile string `yaml:"profile"`
	Target  string `yaml:"target"`
	Query   string `yaml:"query"`
}

// Card kinds.
const (
	CardPredicted = "predicted"
	CardDetected  = "detected"
	// CardDeadline is a failure at a known time: Value returns the seconds
	// left, such as a certificate's remaining validity.
	CardDeadline = "deadline"
)

// Card is one failure of the catalog that the engine reads as data: a trend
// toward a capacity (predicted), a query that returns 1 while the failure
// holds (detected), or the seconds left before a known time (deadline).
type Card struct {
	ID          string   `yaml:"id"`
	FailureMode string   `yaml:"failureMode"`
	Level       string   `yaml:"level"`
	Kind        string   `yaml:"kind"`
	Target      []string `yaml:"target"`
	Usage       string   `yaml:"usage"`
	Capacity    string   `yaml:"capacity"`
	Value       string   `yaml:"value"`
	// Sampled, when set, returns per target the Unix time of the source
	// sample behind Usage or Value, so that a source scraped minutes apart is
	// dated by its sample, not by the time the engine read it.
	Sampled string `yaml:"sampled"`
	// ModeLabel, when set, names a label whose value becomes the failure mode
	// through Modes, for a card that covers several related failures.
	ModeLabel  string            `yaml:"modeLabel"`
	Modes      map[string]string `yaml:"modes"`
	RaiseAfter time.Duration     `yaml:"raiseAfter"`
	ClearAfter time.Duration     `yaml:"clearAfter"`
	Horizon    time.Duration     `yaml:"horizon"`
	Severity   string            `yaml:"severity"`
	Profile    string            `yaml:"profile"`
	Action     string            `yaml:"action"`
	Unit       string            `yaml:"unit"`
	// Source, when set, names a reader outside Prometheus that gives the card
	// its values in place of PromQL: the Kubernetes API, the call graph, OTLP
	// logs or the node agent. A predicted source card reads usage and capacity.
	Source string `yaml:"source"`
	// Above, for a source card, turns the reader's raw value into the
	// failure: 1 above it, 0 otherwise. Zero keeps the reader's 0 or 1.
	Above float64 `yaml:"above"`
	// Evidence, when set, states the reading behind a detected finding.
	Evidence string `yaml:"evidence"`
}

// Journal source kinds.
const (
	JournalCounter   = "counter"
	JournalCondition = "condition"
)

// JournalSource is one query the failure journal reads: a restart counter,
// with the reason of the last termination, or a condition that returns the
// targets where a failure holds now.
type JournalSource struct {
	Type   string   `yaml:"type"`
	Kind   string   `yaml:"kind"`
	Level  string   `yaml:"level"`
	Target []string `yaml:"target"`
	Query  string   `yaml:"query"`
	// Reason, for a counter, returns the last termination reason per target in
	// the label ReasonLabel.
	Reason      string `yaml:"reason"`
	ReasonLabel string `yaml:"reasonLabel"`
	// Cause names a condition's failure in its entries.
	Cause string `yaml:"cause"`
}

// Family is one signal family of the registry, found by the prefixes of its
// metric names.
type Family struct {
	Name     string   `yaml:"name"`
	Prefixes []string `yaml:"prefixes"`
}

// Matches reports whether a metric name belongs to the family.
func (f Family) Matches(name string) bool {
	for _, p := range f.Prefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// Catalog is the set of known signals, roles, failure cards, journal sources
// and signal families.
type Catalog struct {
	Families []Family        `yaml:"families"`
	Signals  []Signal        `yaml:"signals"`
	Roles    []Role          `yaml:"roles"`
	Cards    []Card          `yaml:"cards"`
	Journal  []JournalSource `yaml:"journal"`
}

// Validate reports the first card or journal source that the engine cannot run.
func (c Catalog) Validate() error {
	for _, j := range c.Journal {
		if j.Type == "" || j.Level == "" || len(j.Target) == 0 || j.Query == "" {
			return fmt.Errorf("sources: journal %q: type, level, target and query are required", j.Type)
		}
		if j.Kind != JournalCounter && j.Kind != JournalCondition {
			return fmt.Errorf("sources: journal %q: unknown kind %q", j.Type, j.Kind)
		}
		if j.Kind == JournalCounter && (j.Reason == "") != (j.ReasonLabel == "") {
			return fmt.Errorf("sources: journal %q: reason and reasonLabel go together", j.Type)
		}
	}
	seen := map[string]bool{}
	for _, card := range c.Cards {
		if card.ID == "" || seen[card.ID] {
			return fmt.Errorf("sources: card %q: missing or duplicate id", card.ID)
		}
		seen[card.ID] = true
		if len(card.Target) == 0 || card.Level == "" || (card.FailureMode == "" && card.ModeLabel == "") {
			return fmt.Errorf("sources: card %q: level, target and failure mode are required", card.ID)
		}
		switch card.Kind {
		case CardPredicted:
			if card.Horizon <= 0 || (card.Source == "" && (card.Usage == "" || card.Capacity == "")) {
				return fmt.Errorf("sources: card %q: predicted needs a horizon, and usage and capacity or a source", card.ID)
			}
		case CardDetected:
			if (card.Value == "") == (card.Source == "") {
				return fmt.Errorf("sources: card %q: detected needs a value or a source", card.ID)
			}
		case CardDeadline:
			if card.Value == "" || card.Horizon <= 0 {
				return fmt.Errorf("sources: card %q: deadline needs value and horizon", card.ID)
			}
		default:
			return fmt.Errorf("sources: card %q: unknown kind %q", card.ID, card.Kind)
		}
	}
	return nil
}

// RolesFor returns the roles of a level included in a profile. A wider profile
// keeps the roles of the narrower ones.
func (c Catalog) RolesFor(level, profile string) []Role {
	selected := profileRank[profile]
	var out []Role
	for _, role := range c.Roles {
		if role.Level == level && profileRank[role.Profile] > 0 && profileRank[role.Profile] <= selected {
			out = append(out, role)
		}
	}
	return out
}

// CardsFor returns the cards whose minimum profile is within profile.
func (c Catalog) CardsFor(profile string) []Card {
	selected := profileRank[profile]
	var out []Card
	for _, card := range c.Cards {
		if profileRank[card.Profile] > 0 && profileRank[card.Profile] <= selected {
			out = append(out, card)
		}
	}
	return out
}

// LoadCatalog parses the embedded catalog.yaml.
func LoadCatalog() (Catalog, error) {
	var c Catalog
	if err := yaml.Unmarshal(catalogYAML, &c); err != nil {
		return Catalog{}, fmt.Errorf("sources: parse catalog: %w", err)
	}
	if err := c.Validate(); err != nil {
		return Catalog{}, err
	}
	return c, nil
}
