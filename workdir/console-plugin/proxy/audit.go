package main

import (
	"encoding/json"
	"regexp"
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
// count, retention, gaps and the number of namespaces or nodes in the scope
// describe the whole cluster.
var namespaceCoverage = []string{"scope", "outsideScope", "platform", "version", "seen", "calibratedPercent", "calibration"}

// Report fields a namespace user gets unchanged. Any other field is either
// filtered by namespace below or left out: the first page, the platform and
// Ruptura blocks and the counts by scope are computed on the whole cluster.
var namespaceFields = []string{"schemaVersion", "id", "type", "generatedAt", "historyDepth"}

// callersPrefix starts the evidence line that names callers without their
// namespace, so it cannot be checked.
const callersPrefix = "Can hit its callers:"

// diskPrefix starts the outcome keys of node filesystems.
const diskPrefix = "disk|"

// impactRef reads the namespace/name an impact sentence of the engine starts
// with, such as "Route shop/web sends outside traffic to it".
var impactRef = regexp.MustCompile(`^(?:(?:Route|Ingress|Service) )?([^/\s]+)/\S+ `)

// auditEntry is the part of a risk, finding or ongoing failure the filter reads.
type auditEntry struct {
	ID      string   `json:"id"`
	Card    string   `json:"card"`
	Level   string   `json:"level"`
	Target  string   `json:"target"`
	Exposed []string `json:"exposed"`
	Impact  []string `json:"impact"`
	Rules   []string `json:"rules"`
	Cards   []string `json:"cards"`
}

type auditOutcome struct {
	Key         string `json:"key"`
	Workload    string `json:"workload"`
	Result      string `json:"result"`
	Recurrences int    `json:"recurrences"`
}

// impactNamespace returns the namespace an impact sentence names, or "" when
// it cannot be told.
func impactNamespace(sentence string) string {
	match := impactRef.FindStringSubmatch(sentence)
	if match == nil {
		return ""
	}
	return match[1]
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
// the changes of those entries, the incidents and outcomes of those namespaces,
// and the coverage fields that do not describe the whole cluster. Changes resolved since the last report are
// dropped: their level is no longer known. An answer that only says why the scope
// of the instance has no report goes to everyone as it is.
func filterAudit(raw []byte, f *namespaceFilter) ([]byte, error) {
	var report map[string]json.RawMessage
	if err := json.Unmarshal(raw, &report); err != nil {
		return nil, err
	}
	if _, noReport := report["message"]; noReport {
		return raw, nil
	}
	cluster, err := f.clusterWide()
	if err != nil {
		return nil, err
	}
	if cluster {
		return json.Marshal(withScope(report, scopeCluster))
	}
	return namespaceReport(report, f)
}

func withScope(report map[string]json.RawMessage, scope string) map[string]json.RawMessage {
	out := make(map[string]json.RawMessage, len(report)+1)
	for k, v := range report {
		out[k] = v
	}
	out["scope"] = json.RawMessage(`"` + scope + `"`)
	return out
}

// namespaceReport is the report as a user limited to some namespaces sees it.
func namespaceReport(report map[string]json.RawMessage, f *namespaceFilter) ([]byte, error) {
	out := withScope(pick(report, namespaceFields), scopeNamespaces)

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
	var err error
	if out["changes"], err = filterChanges(report["changes"], visible); err != nil {
		return nil, err
	}
	if out["incidents"], err = filterIncidents(report["incidents"], f); err != nil {
		return nil, err
	}
	if out["outcomes"], err = filterOutcomes(report["outcomes"], f); err != nil {
		return nil, err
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
		keys = append(keys, entryKeys(e)...)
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
	rewritten, err := withVisibleRefs(item, "exposed", e.Exposed, firstSegment, f)
	if err != nil {
		return nil, false, err
	}
	rewritten, err = withVisibleRefs(rewritten, "impact", e.Impact, impactNamespace, f)
	if err != nil {
		return nil, false, err
	}
	rewritten, err = withoutCallers(rewritten)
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

// entryKeys are the keys the engine gives an entry in the changes: each rule
// or card it speaks for, then the target.
func entryKeys(e auditEntry) []string {
	names := append([]string{e.ID, e.Card}, append(e.Rules, e.Cards...)...)
	keys := make([]string, 0, len(names))
	for _, name := range names {
		if name != "" {
			keys = append(keys, name+"|"+e.Target)
		}
	}
	return keys
}

// withoutCallers drops the evidence line that names callers.
func withoutCallers(item json.RawMessage) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(item, &fields); err != nil {
		return nil, err
	}
	var evidence []string
	if json.Unmarshal(fields["evidence"], &evidence) != nil {
		// Risks carry queries and values, never callers.
		return item, nil
	}
	kept := make([]string, 0, len(evidence))
	for _, line := range evidence {
		if !strings.HasPrefix(line, callersPrefix) {
			kept = append(kept, line)
		}
	}
	list, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	fields["evidence"] = list
	return json.Marshal(fields)
}

// withVisibleRefs drops from a list field (exposed pods, impact sentences) the
// references in namespaces the user may not see, or that name none.
func withVisibleRefs(item json.RawMessage, field string, refs []string, namespace func(string) string, f *namespaceFilter) (json.RawMessage, error) {
	if len(refs) == 0 {
		return item, nil
	}
	kept := make([]string, 0, len(refs))
	for _, ref := range refs {
		ns := namespace(ref)
		if ns == "" {
			continue
		}
		ok, err := f.allowed(ns)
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

// filterIncidents keeps the period and the incidents of visible namespaces.
func filterIncidents(raw json.RawMessage, f *namespaceFilter) (json.RawMessage, error) {
	var incidents map[string]json.RawMessage
	if len(raw) == 0 {
		return json.RawMessage(`{"items":[]}`), nil
	}
	if err := json.Unmarshal(raw, &incidents); err != nil {
		return nil, err
	}
	var items []json.RawMessage
	if err := json.Unmarshal(incidents["items"], &items); err != nil {
		return nil, err
	}
	kept := make([]json.RawMessage, 0, len(items))
	for _, item := range items {
		var i struct {
			Workload string `json:"workload"`
			Level    string `json:"level"`
		}
		if err := json.Unmarshal(item, &i); err != nil {
			return nil, err
		}
		if !namespacedLevels[i.Level] {
			continue
		}
		ok, err := f.allowed(firstSegment(i.Workload))
		if err != nil {
			return nil, err
		}
		if ok {
			kept = append(kept, item)
		}
	}
	list, err := json.Marshal(kept)
	if err != nil {
		return nil, err
	}
	out := pick(incidents, []string{"from", "to", "covered"})
	out["items"] = list
	return json.Marshal(out)
}

// filterOutcomes keeps the outcomes of visible namespaces and counts them again.
func filterOutcomes(raw json.RawMessage, f *namespaceFilter) (json.RawMessage, error) {
	var outcomes struct {
		Items []json.RawMessage `json:"items"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &outcomes); err != nil {
			return nil, err
		}
	}
	counts := map[string]int{"predicted": 0, "late": 0, "missed": 0, "notHappened": 0, "alreadyOngoing": 0}
	recurrences := 0
	items := make([]json.RawMessage, 0, len(outcomes.Items))
	for _, item := range outcomes.Items {
		var o auditOutcome
		if err := json.Unmarshal(item, &o); err != nil {
			return nil, err
		}
		if strings.HasPrefix(o.Key, diskPrefix) {
			continue
		}
		ok, err := f.allowed(firstSegment(o.Workload))
		if err != nil {
			return nil, err
		}
		if !ok {
			continue
		}
		items = append(items, item)
		recurrences += o.Recurrences
		if _, known := counts[o.Result]; known {
			counts[o.Result]++
		}
	}
	out := map[string]interface{}{"items": items, "recurrences": recurrences}
	for result, n := range counts {
		out[result] = n
	}
	return json.Marshal(out)
}

// keepFields returns the object with only the named fields.
func keepFields(raw json.RawMessage, names []string) (json.RawMessage, error) {
	var fields map[string]json.RawMessage
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
	}
	return json.Marshal(pick(fields, names))
}

func pick(fields map[string]json.RawMessage, names []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, name := range names {
		if v, ok := fields[name]; ok {
			out[name] = v
		}
	}
	return out
}
