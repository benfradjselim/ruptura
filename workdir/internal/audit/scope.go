package audit

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
)

// Report scopes, the values of spec.level.scope that have a report.
const (
	ReportNamespace = "namespace"
	ReportNode      = "node"
	ReportCluster   = "cluster"
)

// NoReport says why a level scope has no audit report, empty when it has one.
func NoReport(scope string) string {
	if scope != "pod" && scope != "workload" {
		return ""
	}
	return "No audit report at " + scope + " scope. Set scope to namespace, node or cluster."
}

// ReportScope is what the report covers. The selectors apply to the namespace
// level only.
type ReportScope struct {
	Level      string
	Namespaces map[string]string
	Workloads  map[string]string
}

// outside says what each level leaves out.
var outside = map[string][]string{
	ReportNamespace: {"nodes", "control plane", "platform namespaces (default, kube-*, openshift-*)"},
	ReportNode:      {"control plane", "namespaces", "workloads that work"},
}

// unrelated are the readings that say nothing about what a level covers.
var unrelated = map[string][]string{
	ReportNamespace: {"nodes", "poddisruptionbudgets", "node_filesystem_avail_bytes", "node_filesystem_size_bytes"},
	ReportNode:      {"namespaces", "resourcequotas", "limitranges", "poddisruptionbudgets", "kube_resourcequota"},
}

// scopeEssential are the readings one level cannot do without, on top of
// essential.
var scopeEssential = map[string][]string{ReportNamespace: {"namespaces"}, ReportNode: {"nodes"}}

// key names the scope and its selectors, empty for the cluster. What was
// scored or compared under another key does not carry over.
func (s ReportScope) key() string {
	switch s.Level {
	case ReportNamespace:
		return strings.Join([]string{s.Level, selectorText(s.Namespaces), selectorText(s.Workloads)}, "|")
	case ReportNode:
		return s.Level
	}
	return ""
}

func selectorText(selector map[string]string) string {
	return strings.Join(mapped(slices.Sorted(maps.Keys(selector)), func(k string) string { return k + "=" + selector[k] }), ",")
}

// matches reports whether one of the objects of that name has every selected
// label. An object that was not read cannot be shown to match.
func matches(selector map[string]string, objects []map[string]string) bool {
	return len(selector) == 0 || slices.ContainsFunc(objects, func(labels map[string]string) bool {
		for key, value := range selector {
			if labels[key] != value {
				return false
			}
		}
		return true
	})
}

// view is a scope resolved on what one pass read.
type view struct {
	ReportScope
	labels map[string][]map[string]string
	// namespaces are the ones followed, onNodes the workloads with a pod on a
	// node.
	namespaces, onNodes map[string]bool
	nodes               int
}

func (s ReportScope) on(c Cluster) view {
	v := view{ReportScope: s, labels: c.Labels, namespaces: map[string]bool{}, onNodes: map[string]bool{}, nodes: len(c.Nodes)}
	known := slices.Clone(c.Namespaces)
	for _, p := range c.Pods {
		known = append(known, p.Namespace)
		if p.Node != "" {
			v.onNodes[p.Workload()] = true
		}
	}
	for _, ns := range known {
		if !isPlatform(ns) && matches(s.Namespaces, c.Labels[ackKey(ackNamespace, ns)]) {
			v.namespaces[ns] = true
		}
	}
	return v
}

// covers reports whether the namespace level covers an entry.
func (v view) covers(level, target, workload string) bool {
	if level == LevelNode || level == LevelCluster || !v.namespaces[namespaceOf(level, target)] {
		return false
	}
	return level == LevelNamespace || matches(v.Workloads, v.labels[ackKey(ackWorkload, subject(workload, target))])
}

// pods keeps the pods, named namespace/name, a gap may name.
func (v view) pods(names []string) []string {
	if v.Level != ReportNamespace {
		return names
	}
	kept, _ := partition(names, func(name string) bool { return v.namespaces[namespaceOf(LevelWorkload, name)] })
	return kept
}

// apply leaves out of a pass what the scope does not cover, so the state, the
// score and every list of the report follow it.
func (v view) apply(in Input) Input {
	out := in
	switch v.Level {
	case ReportNamespace:
		out = v.onlyNamespaces(in)
		out.Coverage.ScopeCount = len(v.namespaces)
	case ReportNode:
		out = v.onlyNodes(in)
		out.Coverage.ScopeCount = v.nodes
	default:
		out.Coverage.Scope = ReportCluster
		return out
	}
	out.Coverage.Scope, out.Coverage.OutsideScope = v.Level, v.leftOut()
	skipped := func(what string) bool { return slices.Contains(unrelated[v.Level], what) }
	_, out.Coverage.Seen = partition(in.Coverage.Seen, skipped)
	_, out.Coverage.NotSeen = partition(in.Coverage.NotSeen, func(g Gap) bool { return skipped(g.What) })
	return out
}

func (v view) leftOut() []string {
	out := slices.Clone(outside[v.Level])
	if v.Level == ReportNamespace && len(v.Namespaces) > 0 {
		out = append(out, "namespaces not selected")
	}
	if v.Level == ReportNamespace && len(v.Workloads) > 0 {
		out = append(out, "workloads not selected")
	}
	return out
}

func (v view) onlyNamespaces(in Input) Input {
	risk := func(k Risk) bool { return v.covers(k.Level, k.Target, k.Workload) }
	out := in
	out.Ongoing, _ = partition(in.Ongoing, func(o Ongoing) bool { return v.covers(o.Level, o.Target, o.Workload) })
	out.Risks, _ = partition(in.Risks, risk)
	out.Findings, _ = partition(in.Findings, risk)
	out.Incidents.Items, _ = partition(in.Incidents.Items, func(i Incident) bool { return v.covers(i.Level, i.Workload, i.Workload) })
	out.OOMKills = maps.Clone(in.OOMKills)
	maps.DeleteFunc(out.OOMKills, func(workload string, _ time.Time) bool { return !v.covers(LevelWorkload, workload, workload) })
	return out
}

// onlyNodes keeps the nodes and the workloads failing on them. Only the nodes
// are scored: nothing announces a workload at this level.
func (v view) onlyNodes(in Input) Input {
	onNode := func(k Risk) bool { return k.Level == LevelNode }
	failing := map[string]bool{}
	out := in
	out.Ongoing, _ = partition(in.Ongoing, func(o Ongoing) bool {
		if o.Level == LevelNode {
			return true
		}
		keep := o.Level != LevelNamespace && o.Level != LevelCluster && o.Kind != "predicted" && v.onNodes[o.Workload]
		failing[o.Workload] = failing[o.Workload] || keep
		return keep
	})
	out.Risks, _ = partition(in.Risks, onNode)
	out.Findings, _ = partition(in.Findings, onNode)
	out.Incidents.Items, _ = partition(in.Incidents.Items, func(i Incident) bool { return i.Level == LevelNode || failing[i.Workload] })
	out.OOMKills = nil
	return out
}

// scored are the failures the ledger scores.
func (in Input) scored() []Ongoing {
	if in.Coverage.Scope != ReportNode {
		return in.Ongoing
	}
	nodes, _ := partition(in.Ongoing, func(o Ongoing) bool { return o.Level == LevelNode })
	return nodes
}

// scopeText names the scope of a report, with how many it covers. A report
// without one was written before scopes, on the whole cluster.
func (c Coverage) scopeText() string {
	switch c.Scope {
	case ReportNamespace, ReportNode:
		return fmt.Sprintf("%s (%d)", c.Scope, c.ScopeCount)
	}
	return ReportCluster
}
