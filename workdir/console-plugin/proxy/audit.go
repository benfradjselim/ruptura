package main

import (
	"encoding/json"
	"strings"
)

// allNamespaces is the namespace asked for a cluster-wide decision: a
// SelfSubjectAccessReview without a namespace asks for every namespace.
const allNamespaces = ""

// Values of the scope field the proxy adds to an audit report.
const (
	scopeCluster    = "cluster"
	scopeNamespaces = "namespaces"
)

// Levels of audit entries a namespace user may see; node and cluster entries
// are shown only to users who may list pods in every namespace, except the
// cluster entries below.
var namespacedLevels = map[string]bool{"workload": true, "namespace": true}

// Cluster entries about one namespaced object, with a namespace/name target:
// C1, a PodDisruptionBudget that blocks drains. A namespace user sees them in
// its namespaces, reduced to clusterEntryFields, so no node name nor other
// namespace comes with them.
var namespacedClusterIDs = map[string]bool{"C1": true}

var clusterEntryFields = []string{"id", "level", "target", "card", "severity", "summary", "evidence", "action"}

// pdbStatusQuery is the only evidence of a C1 a namespace user gets: the
// status of the PodDisruptionBudget itself.
const pdbStatusQuery = "poddisruptionbudget status"

// Coverage fields kept for a namespace user. The Prometheus address, node
// count, retention and gaps describe the whole cluster.
var namespaceCoverage = []string{"platform", "version", "seen", "calibratedPercent", "calibration"}

// auditEntry is the part of a risk, finding or ongoing failure the filter reads.
type auditEntry struct {
	ID      string   `json:"id"`
	Card    string   `json:"card"`
	Level   string   `json:"level"`
	Target  string   `json:"target"`
	Exposed []string `json:"exposed"`
	Impact  []string `json:"impact"`
}

type auditOutcome struct {
	Key    string `json:"key"`
	Result string `json:"result"`
}

// firstSegment returns the namespace that starts an audit target or pod
// reference, or "" when there is none.
func firstSegment(ref string) string {
	ns, _, _ := strings.Cut(ref, "/")
	return ns
}

// clusterWide reports whether the user may list pods in every namespace.
func (f *namespaceFilter) clusterWide() (bool, error) {
	if ok, seen := f.known[allNamespaces]; seen {
		return ok, nil
	}
	ok, err := f.checker.Allowed(f.ctx, f.token, allNamespaces)
	if err != nil {
		return false, err
	}
	f.known[allNamespaces] = ok
	return ok, nil
}

// filterAudit passes the whole report to a cluster-wide reader. For anyone
// else it keeps the workload and namespace entries of visible namespaces,
// the changes and outcomes of those entries, and the coverage fields that do
// not describe the whole cluster. Changes resolved since the last report are
// dropped: their level is no longer known.
func filterAudit(raw []byte, f *namespaceFilter) ([]byte, error) {
	var report map[string]json.RawMessage
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, err
	}
	cluster, err := f.clusterWide()
	if err != nil {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(report)+1)
	for k, v := range report {
		out[k] = v
	}
	if cluster {
		out["scope"] = json.RawMessage(`"` + scopeCluster + `"`)
		return json.Marshal(out)
	}
	out["scope"] = json.RawMessage(`"` + scopeNamespaces + `"`)

	visible := map[string]bool{}
	for _, list := range []string{"ongoing", "risks", "findings"} {
		kept, keys, err := keepAuditEntries(report[list], f)
		if err != nil {
			return nil, err
		}
		out[list] = kept
		for _, k := range keys {
			visible[k] = true
		}
	}
	steps := []struct {
		field string
		apply func(json.RawMessage, map[string]bool) (json.RawMessage, error)
	}{
		{"changes", filterChanges},
		{"outcomes", filterOutcomes},
	}
	for _, s := range steps {
		if out[s.field], err = s.apply(report[s.field], visible); err != nil {
			return nil, err
		}
	}
	if out["coverage"], err = keepFields(report["coverage"], namespaceCoverage); err != nil {
		return nil, err
	}
	return json.Marshal(out)
}

// keepAuditEntries keeps the visible entries of a list and returns their keys
// as the engine writes them in changes and outcomes.
func keepAuditEntries(raw json.RawMessage, f *namespaceFilter) (json.RawMessage, []string, error) {
	var items []json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, nil, err
		}
	}
	kept := make([]json.RawMessage, 0, len(items))
	var keys []string
	for _, item := range items {
		var e auditEntry
		if err := json.Unmarshal(item, &e); err != nil {
			return nil, nil, err
		}
		rewritten, ok, err := visibleEntry(item, e, f)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			continue
		}
		kept = append(kept, rewritten)
		keys = append(keys, entryKey(e))
	}
	out, err := json.Marshal(kept)
	return out, keys, err
}

// visibleEntry returns the entry as a namespace user may see it, or false.
func visibleEntry(item json.RawMessage, e auditEntry, f *namespaceFilter) (json.RawMessage, bool, error) {
	clusterEntry := e.Level == "cluster" && namespacedClusterIDs[e.ID]
	if !namespacedLevels[e.Level] && !clusterEntry {
		return nil, false, nil
	}
	ok, err := f.allowed(firstSegment(e.Target))
	if err != nil || !ok {
		return nil, false, err
	}
	if clusterEntry {
		reduced, err := reducedClusterEntry(item)
		return reduced, err == nil, err
	}
	rewritten, err := withVisibleRefs(item, "exposed", e.Exposed, f)
	if err != nil {
		return nil, false, err
	}
	rewritten, err = withVisibleRefs(rewritten, "impact", e.Impact, f)
	return rewritten, err == nil, err
}

// reducedClusterEntry keeps clusterEntryFields and, of the evidence, only the
// PodDisruptionBudget status.
func reducedClusterEntry(item json.RawMessage) (json.RawMessage, error) {
	reduced, err := keepFields(item, clusterEntryFields)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(reduced, &fields); err != nil {
		return nil, err
	}
	raw, ok := fields["evidence"]
	if !ok {
		return reduced, nil
	}
	var evidence []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &evidence); err != nil {
		return nil, err
	}
	kept := make([]map[string]json.RawMessage, 0, len(evidence))
	for _, e := range evidence {
		var query string
		if json.Unmarshal(e["query"], &query) == nil && query == pdbStatusQuery {
			kept = append(kept, e)
		}
	}
	if fields["evidence"], err = json.Marshal(kept); err != nil {
		return nil, err
	}
	return json.Marshal(fields)
}

// entryKey is Risk.Key or Ongoing.Key of the engine: id or card, then target.
func entryKey(e auditEntry) string {
	if e.ID != "" {
		return e.ID + "|" + e.Target
	}
	return e.Card + "|" + e.Target
}

// withVisibleRefs drops from a list field (exposed pods, impacted callers)
// the references in namespaces the user may not see.
func withVisibleRefs(item json.RawMessage, field string, refs []string, f *namespaceFilter) (json.RawMessage, error) {
	if len(refs) == 0 {
		return item, nil
	}
	kept := make([]string, 0, len(refs))
	for _, ref := range refs {
		ok, err := f.allowed(firstSegment(ref))
		if err != nil {
			return nil, err
		}
		if ok {
			kept = append(kept, ref)
		}
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(item, &fields); err != nil {
		return nil, err
	}
	list, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	fields[field] = list
	return json.Marshal(fields)
}

func filterChanges(raw json.RawMessage, visible map[string]bool) (json.RawMessage, error) {
	var changes struct {
		Previous   string   `json:"previous,omitempty"`
		New        []string `json:"new"`
		StillOpen  []string `json:"stillOpen"`
		Calibrated []string `json:"calibrated"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &changes); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]interface{}{
		"previous":   changes.Previous,
		"new":        onlyVisible(changes.New, visible),
		"resolved":   []string{},
		"stillOpen":  onlyVisible(changes.StillOpen, visible),
		"calibrated": onlyVisible(changes.Calibrated, visible),
	})
}

func onlyVisible(keys []string, visible map[string]bool) []string {
	kept := []string{}
	for _, k := range keys {
		if visible[k] {
			kept = append(kept, k)
		}
	}
	return kept
}

// filterOutcomes keeps the outcomes of visible entries and counts them again.
func filterOutcomes(raw json.RawMessage, visible map[string]bool) (json.RawMessage, error) {
	var outcomes struct {
		Items []json.RawMessage `json:"items"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &outcomes); err != nil {
			return nil, err
		}
	}
	counts := map[string]int{"predicted": 0, "missed": 0, "notHappened": 0}
	items := make([]json.RawMessage, 0, len(outcomes.Items))
	for _, item := range outcomes.Items {
		var o auditOutcome
		if err := json.Unmarshal(item, &o); err != nil {
			return nil, err
		}
		if !visible[o.Key] {
			continue
		}
		items = append(items, item)
		if _, known := counts[o.Result]; known {
			counts[o.Result]++
		}
	}
	return json.Marshal(map[string]interface{}{
		"predicted": counts["predicted"], "missed": counts["missed"], "notHappened": counts["notHappened"], "items": items,
	})
}

// keepFields returns the object with only the named fields.
func keepFields(raw json.RawMessage, names []string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
	}
	out := map[string]json.RawMessage{}
	for _, name := range names {
		if v, ok := fields[name]; ok {
			out[name] = v
		}
	}
	return json.Marshal(out)
}
