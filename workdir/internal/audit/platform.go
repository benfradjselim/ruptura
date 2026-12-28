package audit

import (
	"slices"
	"strings"
)

// rupturaNamespace is the default namespace of the operator.
const rupturaNamespace = "ruptura-system"

// platformPosture are the rules whose platform entries are only counted: the
// user does not set the limits of the platform.
var platformPosture = []string{"W1", "NS2"}

// isPlatform reports whether a namespace belongs to the cluster itself.
func isPlatform(ns string) bool {
	return ns == "default" || ns == "openshift" || strings.HasPrefix(ns, "openshift-") || strings.HasPrefix(ns, "kube-")
}

// namespaceOf is the namespace of an entry, empty for nodes and the cluster.
func namespaceOf(level, target string) string {
	ns, _, namespaced := strings.Cut(target, "/")
	if level == LevelNode || (level == LevelCluster && !namespaced) {
		return ""
	}
	return ns
}

func (r Risk) namespace() string    { return namespaceOf(r.Level, r.Target) }
func (o Ongoing) namespace() string { return namespaceOf(o.Level, o.Target) }

// isOwn reports whether a namespace is Ruptura's: the operator's, or the one
// the engine runs in.
func isOwn(ns, self string) bool {
	return ns != "" && (ns == rupturaNamespace || ns == self)
}

// splitBlocks moves what is Ruptura's own and the platform posture out of the
// lists of a report. Failures and other risks of the platform stay.
func splitBlocks(r Report, self string) Report {
	ownRisk := func(k Risk) bool { return isOwn(k.namespace(), self) }
	posture := func(k Risk) bool {
		return isPlatform(k.namespace()) && slices.Contains(platformPosture, k.ID)
	}
	out := r
	out.Ruptura.Ongoing, out.Ongoing = partition(r.Ongoing, func(o Ongoing) bool { return isOwn(o.namespace(), self) })
	out.Ruptura.Risks, out.Risks = partition(r.Risks, ownRisk)
	out.Ruptura.Findings, out.Findings = partition(r.Findings, ownRisk)
	out.Ruptura.Incidents, out.Incidents.Items = partition(r.Incidents.Items, func(i Incident) bool { return isOwn(i.namespace(), self) })
	dated, risks := partition(out.Risks, posture)
	undated, findings := partition(out.Findings, posture)
	out.Risks, out.Findings = risks, findings
	out.Platform = newPosture(append(dated, undated...))
	return out
}

func newPosture(items []Risk) Posture {
	out := Posture{Counts: map[string]int{}, Items: make([]Risk, len(items))}
	for i, item := range items {
		item.Action, item.Advice = "", nil
		out.Items[i] = item
		out.Counts[item.ID]++
	}
	return out
}

// partition splits a list in two, in the same order.
func partition[T any](in []T, match func(T) bool) (yes, no []T) {
	yes, no = []T{}, []T{}
	for _, item := range in {
		if match(item) {
			yes = append(yes, item)
		} else {
			no = append(no, item)
		}
	}
	return yes, no
}

// allRisks are the risks and findings of every block of the report.
func (r Report) allRisks() []Risk {
	return slices.Concat(r.Risks, r.Findings, r.Ruptura.Risks, r.Ruptura.Findings, r.Platform.Items)
}

// allOngoing are the failures of every block of the report.
func (r Report) allOngoing() []Ongoing { return slices.Concat(r.Ongoing, r.Ruptura.Ongoing) }
