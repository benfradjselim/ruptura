package cards

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"regexp"

	"gopkg.in/yaml.v3"
)

var (
	idPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	// levels are the levels a RupturaInstance covers. A card the engine runs
	// takes the level of its engine card; container and application remain
	// for cards no engine card runs yet, until they become engine cards.
	levels = set("pod", "workload", "namespace", "node", "cluster", "container", "application")
	// areas are the finer grouping of the public catalog.
	areas    = set("container", "pod", "workload", "namespace", "node", "network", "storage", "control-plane", "cluster", "application")
	possible = set("yes", "partial", "no")
	statuses = set("tested", "implemented", "planned", "not-covered")
	// predictabilities is what Ruptura promises for a failure: a forecast or
	// fast detection only.
	predictabilities = set("predictable", "detect_only")
	kinds            = set("detected", "predicted", "deadline")
	auditIDPattern   = regexp.MustCompile(`^(W|N|NS|C)[0-9]+$`)
	auditKinds       = set("deadline", "finding")
	auditDeadlines   = set("trend_to_limit", "peak_vs_limit")
)

func set(values ...string) map[string]bool {
	m := map[string]bool{}
	for _, v := range values {
		m[v] = true
	}
	return m
}

// Load reads every *.yaml file at the root of fsys as a list of cards. An
// unknown field is an error, so a typo cannot drop a value silently.
func Load(fsys fs.FS) ([]Card, error) {
	files, err := fs.Glob(fsys, "*.yaml")
	if err != nil {
		return nil, fmt.Errorf("cards: list files: %w", err)
	}
	if len(files) == 0 {
		return nil, errors.New("cards: no *.yaml file")
	}
	var cards []Card
	for _, file := range files {
		raw, err := fs.ReadFile(fsys, file)
		if err != nil {
			return nil, fmt.Errorf("cards: read %s: %w", file, err)
		}
		var found []Card
		dec := yaml.NewDecoder(bytes.NewReader(raw))
		dec.KnownFields(true)
		if err := dec.Decode(&found); err != nil {
			return nil, fmt.Errorf("cards: %s: %w", file, err)
		}
		cards = append(cards, found...)
	}
	return cards, nil
}

// Validate checks the cards on their own, without the engine: unique ids,
// required fields, allowed values and the predictability rule. It returns
// every problem found, joined.
func Validate(cards []Card) error {
	var errs []error
	seen := map[string]bool{}
	auditIDs := map[string]bool{}
	for _, c := range cards {
		if c.Audit != nil {
			if auditIDs[c.Audit.ID] {
				errs = append(errs, fmt.Errorf("card %s: audit id %s is used twice", c.ID, c.Audit.ID))
			}
			auditIDs[c.Audit.ID] = true
			errs = append(errs, validateAudit(c.ID, *c.Audit)...)
		}
		if !idPattern.MatchString(c.ID) || seen[c.ID] {
			errs = append(errs, fmt.Errorf("card %q: id must be unique kebab-case", c.ID))
		}
		seen[c.ID] = true
		errs = append(errs, validateCard(c)...)
		for _, r := range c.Engine {
			errs = append(errs, validateRule(c.ID, r)...)
		}
	}
	return errors.Join(errs...)
}

func validateCard(c Card) []error {
	var errs []error
	for field, value := range map[string]string{"title": c.Title, "symptom": c.Symptom, "impact": c.Impact, "detect.rule": c.Detect.Rule, "predict.precursor": c.Predict.Precursor, "predictability_reason": c.PredictabilityReason, "action": c.Action} {
		if value == "" {
			errs = append(errs, fmt.Errorf("card %s: %s is empty", c.ID, field))
		}
	}
	if len(c.Detect.Inputs) == 0 || len(c.Sources) == 0 || len(c.PropagatesTo) == 0 {
		errs = append(errs, fmt.Errorf("card %s: detect.inputs, sources and propagates_to need at least one entry", c.ID))
	}
	if !areas[c.Area] {
		errs = append(errs, fmt.Errorf("card %s: area %q not allowed", c.ID, c.Area))
	}
	if !levels[c.Level] || !possible[c.Predict.Possible] || !statuses[c.Ruptura.Status] {
		errs = append(errs, fmt.Errorf("card %s: level %q, predict.possible %q or status %q not allowed", c.ID, c.Level, c.Predict.Possible, c.Ruptura.Status))
	}
	if !predictabilities[c.Predictability] {
		errs = append(errs, fmt.Errorf("card %s: predictability %q not allowed", c.ID, c.Predictability))
	}
	if c.Predictability == "predictable" && c.Predict.Possible != "yes" {
		errs = append(errs, fmt.Errorf("card %s: a predictable card needs predict.possible yes, got %q", c.ID, c.Predict.Possible))
	}
	if c.Ruptura.Status == "tested" && c.Ruptura.Mode == "" {
		errs = append(errs, fmt.Errorf("card %s: a tested card names its engine mode", c.ID))
	}
	if (c.Ruptura.Status == "planned" || c.Ruptura.Status == "not-covered") && (c.Ruptura.Mode != "" || len(c.Engine) > 0) {
		errs = append(errs, fmt.Errorf("card %s: status %s cannot name an engine mode or rule", c.ID, c.Ruptura.Status))
	}
	return errs
}

func validateRule(cardID string, r EngineRule) []error {
	var errs []error
	if !idPattern.MatchString(r.ID) {
		errs = append(errs, fmt.Errorf("card %s: engine rule id %q must be kebab-case", cardID, r.ID))
	}
	if !kinds[r.Kind] {
		errs = append(errs, fmt.Errorf("card %s: engine rule %s: kind %q not allowed", cardID, r.ID, r.Kind))
	}
	return errs
}

func validateAudit(cardID string, a Audit) []error {
	var errs []error
	if !auditIDPattern.MatchString(a.ID) || !auditKinds[a.Kind] || a.Condition == "" {
		errs = append(errs, fmt.Errorf("card %s: audit needs an id like N1, a kind deadline or finding, and a condition", cardID))
	}
	switch a.Kind {
	case "deadline":
		if !auditDeadlines[a.Deadline] || a.MinHistory <= 0 {
			errs = append(errs, fmt.Errorf("card %s: an audit deadline needs a deadline computation and a minHistory", cardID))
		}
	case "finding":
		if a.Deadline != "none" || a.MinHistory != 0 {
			errs = append(errs, fmt.Errorf("card %s: an audit finding has deadline none and no minHistory", cardID))
		}
	}
	return errs
}
