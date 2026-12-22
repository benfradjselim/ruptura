package audit

import (
	"fmt"
	"strings"
)

const (
	impactUnknown = "not established"
	// maxImpactShown keeps a line short; the JSON report has every entry.
	maxImpactShown = 5
)

// Impacts says, for each workload in the namespace/name form, who its failure
// hits. A workload that is not in it has no proven impact.
type Impacts map[string][]string

func (i Impacts) risks(in []Risk) []Risk {
	out := make([]Risk, len(in))
	for n, r := range in {
		r.Impact = i.of(r.Level, r.Workload)
		r.ImpactProven = len(r.Impact) > 0
		out[n] = r
	}
	return out
}

func (i Impacts) ongoing(in []Ongoing) []Ongoing {
	out := make([]Ongoing, len(in))
	for n, o := range in {
		o.Impact = i.of(o.Level, o.Workload)
		o.ImpactProven = len(o.Impact) > 0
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

func impactText(impact []string) string {
	if len(impact) == 0 {
		return impactUnknown
	}
	if len(impact) <= maxImpactShown {
		return strings.Join(impact, "; ")
	}
	return fmt.Sprintf("%s; and %d more", strings.Join(impact[:maxImpactShown], "; "), len(impact)-maxImpactShown)
}
