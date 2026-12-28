package audit

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	impactUnknown = "not established"
	// maxImpactShown keeps a line short; the JSON report has every entry.
	maxImpactShown = 5
)

// serviceOnly is the sentence of a Service with no known caller. It shows how
// the workload is exposed, not that anyone uses it.
var serviceOnly = regexp.MustCompile(`^Service (\S+) points to it$`)

// Impacts says, for each workload in the namespace/name form, who its failure
// hits. A workload that is not in it has no proven impact.
type Impacts map[string][]string

func (i Impacts) risks(in []Risk) []Risk {
	out := make([]Risk, len(in))
	for n, r := range in {
		r.Impact = i.of(r.Level, r.Workload)
		r.ImpactProven = isImpactProven(r.Impact)
		out[n] = r
	}
	return out
}

func (i Impacts) ongoing(in []Ongoing) []Ongoing {
	out := make([]Ongoing, len(in))
	for n, o := range in {
		o.Impact = i.of(o.Level, o.Workload)
		o.ImpactProven = isImpactProven(o.Impact)
		out[n] = o
	}
	return out
}

func (i Impacts) of(level, workload string) []string {
	if level != LevelWorkload {
		return nil
	}
	return i[workload]
}

// isImpactProven reports a caller seen or configured, or outside traffic.
func isImpactProven(impact []string) bool { return len(callers(impact)) > 0 }

func callers(impact []string) []string {
	return slices.DeleteFunc(slices.Clone(impact), serviceOnly.MatchString)
}

// unprovenText says the impact is not known, and which Services expose the
// workload.
func unprovenText(impact []string) string {
	var services []string
	for _, sentence := range impact {
		if match := serviceOnly.FindStringSubmatch(sentence); match != nil {
			services = append(services, match[1])
		}
	}
	if len(services) == 0 {
		return impactUnknown
	}
	return fmt.Sprintf("%s (exposed by Service %s)", impactUnknown, strings.Join(services, ", "))
}

func impactText(uses []string) string {
	impact := callers(uses)
	if len(impact) == 0 {
		return unprovenText(uses)
	}
	if len(impact) <= maxImpactShown {
		return strings.Join(impact, "; ")
	}
	return fmt.Sprintf("%s; and %d more", strings.Join(impact[:maxImpactShown], "; "), len(impact)-maxImpactShown)
}
