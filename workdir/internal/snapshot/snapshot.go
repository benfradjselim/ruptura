// Package snapshot takes a picture of an object at an alert or a failure, in
// every signal family the engine can reach: metrics of the object, its owner
// and its node at three resolutions, Kubernetes Events, recent changes, OTLP
// log counters and service graph metrics of its calls. A family the engine
// cannot fill is marked absent with the reason, never left out, so that a
// learned model knows a missing signal from a quiet one.
package snapshot

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/eventlog"
	"github.com/benfradjselim/ruptura/internal/families"
	"github.com/benfradjselim/ruptura/internal/logburst"
	"github.com/benfradjselim/ruptura/internal/sources"
)

// Family statuses.
const (
	StatusPresent = "present"
	StatusPartial = "partial"
	StatusAbsent  = "absent"
)

// Family names.
const (
	FamilyMetrics = "metrics"
	FamilyEvents  = "events"
	FamilyChanges = "changes"
	FamilyLogs    = "logs"
	FamilyTraces  = "traces"
	FamilyDeep    = "deep"
)

// SchemaVersion is the version of the snapshot format.
const SchemaVersion = 1

// Resolution is one range window of a snapshot.
type Resolution struct {
	Step time.Duration `json:"step"`
	Span time.Duration `json:"span"`
}

// Resolutions are the windows of metrics and traces, ending at the snapshot.
var Resolutions = []Resolution{{30 * time.Second, time.Hour}, {5 * time.Minute, 24 * time.Hour}, {time.Hour, 7 * 24 * time.Hour}}

// Request names what to picture.
type Request struct {
	Trigger   string    `json:"trigger"` // alert or failure
	TriggerID string    `json:"triggerId"`
	Mode      string    `json:"mode"` // failure mode of an alert, or journal type of a failure
	Category  string    `json:"category"`
	Level     string    `json:"level"`
	Target    string    `json:"target"`
	Workload  string    `json:"workload,omitempty"`
	At        time.Time `json:"at"`
}

// Object is one of the objects pictured.
type Object struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name"`
}

// Query is one metric query of a snapshot and its series per resolution.
type Query struct {
	Name    string   `json:"name"`
	Of      string   `json:"of"` // object, owner, node, server or client
	Node    string   `json:"node,omitempty"`
	Windows []Window `json:"windows"`
	Error   string   `json:"error,omitempty"`
}

// Snapshot categories, which set how long a snapshot is kept.
const (
	// CategoryScored is a predicted alert or a predictable failure: training data.
	CategoryScored = "scored"
	// CategoryDetectOnly is a detection or a failure not predictable by the
	// current engine, where L2 will look for warning signs.
	CategoryDetectOnly = "detect-only"
	// CategoryUnscorable is an alert whose failure type no journal type matches.
	CategoryUnscorable = "unscorable"
)

// nodeSlot is how long the node metrics of one snapshot are shared by the
// next snapshots of objects on the same node.
const nodeSlot = 10 * time.Minute

// NodePart is the node metrics of one node taken once in a slot and shared by
// the snapshots of that slot. At is when it was taken: a snapshot reusing it
// has node windows ending at At, not at its own time.
type NodePart struct {
	Node    string    `json:"node"`
	Slot    time.Time `json:"slot"`
	At      time.Time `json:"at"`
	Queries []Query   `json:"queries"`
}

// NodeRef names the node part a snapshot's node metrics come from.
type NodeRef struct {
	Node string    `json:"node"`
	Slot time.Time `json:"slot"`
	At   time.Time `json:"at"`
}

// NodeParts stores and finds node parts.
type NodeParts interface {
	GetNodePart(node string, slot time.Time) (NodePart, bool, error)
	PutNodePart(NodePart) error
}

// Window is the result of a query at one resolution.
type Window struct {
	Step   time.Duration         `json:"step"`
	Span   time.Duration         `json:"span"`
	Series []sources.RangeSeries `json:"series"`
}

// Family is one signal family: its status, why it is not present, its data.
type Family struct {
	Status string      `json:"status"`
	Reason string      `json:"reason,omitempty"`
	Data   interface{} `json:"data,omitempty"`
}

// Snapshot is the picture of an object at one time.
type Snapshot struct {
	ID       string            `json:"id"`
	Schema   int               `json:"schema"`
	Request  Request           `json:"request"`
	Object   Object            `json:"object"`
	Owner    *Object           `json:"owner,omitempty"`
	Nodes    []string          `json:"nodes,omitempty"`
	Depth    string            `json:"depth"`
	Families map[string]Family `json:"families"`
	// Signals are the signal families the cluster has, from discovery.
	Signals []families.Status `json:"signals,omitempty"`
	// NodeRefs name the shared node parts of the metrics family.
	NodeRefs []NodeRef `json:"nodeRefs,omitempty"`
}

// Sources are what a snapshot reads; any of them may be nil.
type Sources struct {
	Prometheus interface {
		QueryRange(ctx context.Context, q string, start, end time.Time, step time.Duration) ([]sources.RangeSeries, error)
		QueryVector(ctx context.Context, q string) ([]sources.Series, error)
	}
	Events interface {
		ListEvents(ctx context.Context, namespace, fieldSelector string) ([]discovery.Event, error)
	}
	// PodOwner, when set, names the workload of a pod, live or gone.
	PodOwner func(namespace, pod string) (kind, name string, ok bool)
	Changes  func(since time.Time) []discovery.Change
	Logs     *logburst.Counter
	Services func(workload string) []string // service names of a workload in the call graph
	Catalog  sources.Catalog
	Depth    string
	Signals  func() []families.Status
	// NodeParts, when set, shares node metrics between the snapshots of a slot.
	NodeParts NodeParts
	// EventLog, when set, gives the Events recorded by the engine in a
	// period, the losses of the avalanche cap, and when recording began.
	EventLog func(from, to time.Time) ([]eventlog.Group, []eventlog.Loss, time.Time, error)
}

// Build takes the snapshot of req. Each family is filled on its own: one that
// fails or has nothing is marked, the others still go.
func Build(ctx context.Context, src Sources, req Request, id string) Snapshot {
	obj, owner := objects(req)
	snap := Snapshot{ID: id, Schema: SchemaVersion, Request: req, Object: obj, Owner: owner, Depth: src.Depth, Families: map[string]Family{}}
	snap.Nodes = nodesOf(ctx, src, obj, owner)
	snap.Families[FamilyMetrics], snap.NodeRefs = metricsFamily(ctx, src, req.At, obj, owner, snap.Nodes)
	snap.Families[FamilyEvents] = eventsFamily(ctx, src, req.At, obj, owner, snap.Nodes)
	// Changes, logs and traces belong to a workload: the object itself, or
	// the workload that owns it.
	w := workloadOf(obj, owner)
	snap.Families[FamilyChanges] = changesFamily(src, req.At, w)
	snap.Families[FamilyLogs] = logsFamily(src, req.At, w)
	snap.Families[FamilyTraces] = tracesFamily(ctx, src, req.At, w)
	if src.Signals != nil {
		snap.Signals = src.Signals()
	}
	snap.Families[FamilyDeep] = Family{Status: StatusAbsent, Reason: "deep signals (eBPF, traces, runtime) are part of Ruptura Autopilot"}
	return snap
}

// objects finds the pictured object and its owning workload from the target:
// namespace/pod[/container] for a pod, namespace/Kind/name for a workload, the
// first part for a node, and the card target itself otherwise.
func objects(req Request) (Object, *Object) {
	parts := strings.Split(req.Target, "/")
	workload := func(key string) *Object {
		p := strings.Split(key, "/")
		if len(p) != 3 {
			return nil
		}
		return &Object{Kind: p[1], Namespace: p[0], Name: p[2]}
	}
	switch {
	case req.Level == "pod" && len(parts) >= 2:
		return Object{Kind: "Pod", Namespace: parts[0], Name: parts[1]}, workload(req.Workload)
	case req.Level == "node":
		return Object{Kind: "Node", Name: parts[0]}, nil
	}
	if w := workload(req.Target); w != nil && isWorkloadKind(w.Kind) {
		return *w, nil
	}
	return Object{Kind: "Target", Name: req.Target}, nil
}

func isWorkloadKind(kind string) bool {
	switch kind {
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job", "CronJob":
		return true
	}
	return false
}

// workloadOf is the workload a snapshot reads owner signals for.
func workloadOf(obj Object, owner *Object) *Object {
	if owner != nil {
		return owner
	}
	if isWorkloadKind(obj.Kind) {
		return &obj
	}
	return nil
}

// nodesOf finds the nodes the pod or the workload's pods run on.
func nodesOf(ctx context.Context, src Sources, obj Object, owner *Object) []string {
	if obj.Kind == "Node" {
		return []string{obj.Name}
	}
	if src.Prometheus == nil {
		return nil
	}
	var q string
	var ok bool
	switch {
	case obj.Kind == "Pod":
		q, ok = restrict("kube_pod_info", map[string]string{"namespace": obj.Namespace, "pod": obj.Name})
	case isWorkloadKind(obj.Kind):
		q, ok = podsOf("kube_pod_info", obj.Namespace, obj.Kind, obj.Name)
	}
	if !ok {
		return nil
	}
	series, err := src.Prometheus.QueryVector(ctx, q)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, s := range series {
		if n := s.Labels["node"]; n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

type namedQuery struct{ name, of, node, q string }

// metricQueries lists the catalog queries that apply to the object, its owner
// and its nodes, narrowed to them.
func metricQueries(cat sources.Catalog, obj Object, owner *Object, nodes []string) []namedQuery {
	var out []namedQuery
	add := func(name, of, q string, ok bool) {
		if ok {
			out = append(out, namedQuery{name: name, of: of, q: q})
		}
	}
	podRoles := cat.RolesFor("pod", sources.ProfileStandard)
	if obj.Kind == "Pod" {
		for _, r := range podRoles {
			q, ok := restrict(r.Query, map[string]string{"namespace": obj.Namespace, "pod": obj.Name})
			add(r.Name, "object", q, ok)
		}
	}
	if w := workloadOf(obj, owner); w != nil {
		of := "owner"
		if owner == nil {
			of = "object"
		}
		target := strings.ToLower(w.Kind)
		for _, r := range cat.RolesFor("workload", sources.ProfileStandard) {
			if r.Target == target {
				q, ok := restrict(r.Query, map[string]string{"namespace": w.Namespace, target: w.Name})
				add(r.Name, of, q, ok)
			}
		}
		if obj.Kind != "Pod" {
			for _, r := range podRoles {
				q, ok := podsOf(r.Query, w.Namespace, w.Kind, w.Name)
				add(r.Name+" (pods)", of, q, ok)
			}
		}
	}
	for _, node := range nodes {
		for _, c := range cat.Cards {
			if c.Level != "node" || c.Source != "" || len(c.Target) == 0 || (c.Target[0] != "instance" && c.Target[0] != "node") {
				continue
			}
			for field, q := range map[string]string{"usage": c.Usage, "capacity": c.Capacity, "value": c.Value} {
				if q == "" {
					continue
				}
				if nq, ok := restrict(q, map[string]string{c.Target[0]: node}); ok {
					out = append(out, namedQuery{name: c.ID + "." + field, of: "node", node: node, q: nq})
				}
			}
		}
	}
	if obj.Kind == "Target" {
		out = append(out, cardTargetQueries(cat, obj.Name)...)
	}
	sort.Slice(out, func(i, j int) bool {
		return queryKey(out[i].of, out[i].node, out[i].name) < queryKey(out[j].of, out[j].node, out[j].name)
	})
	return out
}

func queryKey(of, node, name string) string { return of + "\x00" + node + "\x00" + name }

func sortQueries(qs []Query) {
	sort.Slice(qs, func(i, j int) bool {
		return queryKey(qs[i].Of, qs[i].Node, qs[i].Name) < queryKey(qs[j].Of, qs[j].Node, qs[j].Name)
	})
}

// cardTargetQueries are the queries of every card whose target this is, for a
// cluster, namespace or workload object other than a Deployment-like workload.
func cardTargetQueries(cat sources.Catalog, target string) []namedQuery {
	parts := strings.Split(target, "/")
	var out []namedQuery
	for _, c := range cat.Cards {
		if c.Source != "" || len(c.Target) != len(parts) {
			continue
		}
		labels := map[string]string{}
		for i, name := range c.Target {
			labels[name] = parts[i]
		}
		for field, q := range map[string]string{"usage": c.Usage, "capacity": c.Capacity, "value": c.Value} {
			if q == "" {
				continue
			}
			if nq, ok := restrict(q, labels); ok {
				out = append(out, namedQuery{name: c.ID + "." + field, of: "object", q: nq})
			}
		}
	}
	return out
}

func metricsFamily(ctx context.Context, src Sources, at time.Time, obj Object, owner *Object, nodes []string) (Family, []NodeRef) {
	if src.Prometheus == nil {
		return Family{Status: StatusAbsent, Reason: "no Prometheus source configured"}, nil
	}
	queries := metricQueries(src.Catalog, obj, owner, nodes)
	if len(queries) == 0 {
		return Family{Status: StatusAbsent, Reason: "no catalog query applies to this object"}, nil
	}
	var own []namedQuery
	byNode := map[string][]namedQuery{}
	for _, q := range queries {
		if q.node != "" && src.NodeParts != nil {
			byNode[q.node] = append(byNode[q.node], q)
			continue
		}
		own = append(own, q)
	}
	results, failed, series := rangeAll(ctx, src, at, own)
	var refs []NodeRef
	for _, node := range sortedKeys(byNode) {
		part, n, f := nodePart(ctx, src, at, node, byNode[node])
		results = append(results, part.Queries...)
		series, failed = series+n, failed+f
		refs = append(refs, NodeRef{Node: part.Node, Slot: part.Slot, At: part.At})
	}
	sortQueries(results)
	switch {
	case series == 0 && failed == len(queries):
		return Family{Status: StatusAbsent, Reason: fmt.Sprintf("all %d queries failed", failed), Data: results}, refs
	case series == 0:
		return Family{Status: StatusAbsent, Reason: "no series for this object in Prometheus", Data: results}, refs
	case failed > 0:
		return Family{Status: StatusPartial, Reason: fmt.Sprintf("%d of %d queries failed", failed, len(queries)), Data: results}, refs
	}
	return Family{Status: StatusPresent, Data: results}, refs
}

// nodePart returns the node metrics of node for the slot of at: the part
// already taken in that slot, or a new one taken now and stored. It also
// returns the series count and the failed queries of the part.
func nodePart(ctx context.Context, src Sources, at time.Time, node string, queries []namedQuery) (NodePart, int, int) {
	slot := at.Truncate(nodeSlot)
	if part, ok, err := src.NodeParts.GetNodePart(node, slot); err == nil && ok {
		series, failed := 0, 0
		for _, q := range part.Queries {
			if q.Error != "" {
				failed++
			}
			for _, w := range q.Windows {
				series += len(w.Series)
			}
		}
		return part, series, failed
	}
	results, failed, series := rangeAll(ctx, src, at, queries)
	part := NodePart{Node: node, Slot: slot, At: at, Queries: results}
	_ = src.NodeParts.PutNodePart(part) // a part not stored is taken again by the next snapshot
	return part, series, failed
}

func sortedKeys(m map[string][]namedQuery) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// queriesOf reads the metric queries of a family's data, taken in this process
// ([]Query) or decoded from storage (generic JSON).
func queriesOf(data interface{}) []Query {
	if qs, ok := data.([]Query); ok {
		return qs
	}
	if data == nil {
		return nil
	}
	raw, err := json.Marshal(data)
	if err != nil {
		return nil
	}
	var qs []Query
	if json.Unmarshal(raw, &qs) != nil {
		return nil
	}
	return qs
}

// Strip removes from a snapshot the node metrics kept in node parts, for
// storage; Rebuild puts them back.
func Strip(snap Snapshot) Snapshot {
	if len(snap.NodeRefs) == 0 {
		return snap
	}
	shared := map[string]bool{}
	for _, r := range snap.NodeRefs {
		shared[r.Node] = true
	}
	f := snap.Families[FamilyMetrics]
	queries := queriesOf(f.Data)
	kept := make([]Query, 0, len(queries))
	for _, q := range queries {
		if q.Node == "" || !shared[q.Node] {
			kept = append(kept, q)
		}
	}
	f.Data = kept
	families := make(map[string]Family, len(snap.Families))
	for k, v := range snap.Families {
		families[k] = v
	}
	families[FamilyMetrics] = f
	snap.Families = families
	return snap
}

// Rebuild puts the node metrics of the referenced parts back into a stored
// snapshot. A part missing from parts leaves its node metrics out and marks
// the metrics family partial.
func Rebuild(snap Snapshot, parts []NodePart) Snapshot {
	if len(snap.NodeRefs) == 0 {
		return snap
	}
	f := snap.Families[FamilyMetrics]
	queries := append([]Query(nil), queriesOf(f.Data)...)
	missing := 0
	for _, r := range snap.NodeRefs {
		found := false
		for _, p := range parts {
			if p.Node == r.Node && p.Slot.Equal(r.Slot) {
				queries = append(queries, p.Queries...)
				found = true
				break
			}
		}
		if !found {
			missing++
		}
	}
	sortQueries(queries)
	f.Data = queries
	if missing > 0 && f.Status == StatusPresent {
		f.Status, f.Reason = StatusPartial, fmt.Sprintf("%d shared node parts no longer stored", missing)
	}
	families := make(map[string]Family, len(snap.Families))
	for k, v := range snap.Families {
		families[k] = v
	}
	families[FamilyMetrics] = f
	snap.Families = families
	return snap
}

// rangeAll runs each query at every resolution.
func rangeAll(ctx context.Context, src Sources, at time.Time, queries []namedQuery) ([]Query, int, int) {
	results := make([]Query, 0, len(queries))
	failed, series := 0, 0
	for _, nq := range queries {
		res := Query{Name: nq.name, Of: nq.of, Node: nq.node}
		for _, r := range Resolutions {
			got, err := src.Prometheus.QueryRange(ctx, nq.q, at.Add(-r.Span), at, r.Step)
			if err != nil {
				res.Error = err.Error()
				break
			}
			series += len(got)
			res.Windows = append(res.Windows, Window{Step: r.Step, Span: r.Span, Series: got})
		}
		if res.Error != "" {
			failed++
		}
		results = append(results, res)
	}
	return results, failed, series
}

// eventTTLNote states why Events are partial: the API keeps them hours, not days.
const eventTTLNote = "Kubernetes keeps Events a few hours by default; older Events of the window may be gone"

func eventsFamily(ctx context.Context, src Sources, at time.Time, obj Object, owner *Object, nodes []string) Family {
	if src.EventLog != nil {
		return recordedEvents(src, at, obj, owner, nodes)
	}
	if src.Events == nil {
		return Family{Status: StatusAbsent, Reason: "no Kubernetes API access"}
	}
	from := at.Add(-7 * 24 * time.Hour)
	var events []discovery.Event
	var errs []string
	keep := func(list []discovery.Event, match func(discovery.Event) bool) {
		for _, e := range list {
			if match(e) && !e.Last.Before(from) && !e.Last.After(at.Add(time.Minute)) {
				events = append(events, e)
			}
		}
	}
	if ns := firstNamespace(obj, owner); ns != "" {
		list, err := src.Events.ListEvents(ctx, ns, "")
		if err != nil {
			errs = append(errs, err.Error())
		}
		keep(list, func(e discovery.Event) bool { return related(src, e.Kind, e.Name, obj, owner) })
	}
	for _, node := range nodes {
		list, err := src.Events.ListEvents(ctx, "", "involvedObject.kind=Node,involvedObject.name="+node)
		if err != nil {
			errs = append(errs, err.Error())
		}
		keep(list, func(discovery.Event) bool { return true })
	}
	sort.Slice(events, func(i, j int) bool { return events[i].Last.Before(events[j].Last) })
	if len(errs) > 0 && len(events) == 0 {
		return Family{Status: StatusAbsent, Reason: strings.Join(errs, "; ")}
	}
	return Family{Status: StatusPartial, Reason: eventTTLNote, Data: events}
}

// recordedEvents reads the Events the engine recorded for the object, its
// owner, its pods and its nodes over the 7-day window.
func recordedEvents(src Sources, at time.Time, obj Object, owner *Object, nodes []string) Family {
	from := at.Add(-7 * 24 * time.Hour)
	groups, losses, since, err := src.EventLog(from, at.Add(time.Minute))
	if err != nil {
		return Family{Status: StatusAbsent, Reason: "event log not read: " + err.Error()}
	}
	onNode := map[string]bool{}
	for _, n := range nodes {
		onNode[n] = true
	}
	ns := firstNamespace(obj, owner)
	var kept []eventlog.Group
	for _, g := range groups {
		if (g.Kind == "Node" && onNode[g.Name]) || (g.Namespace == ns && ns != "" && related(src, g.Kind, g.Name, obj, owner)) {
			kept = append(kept, g)
		}
	}
	dropped := 0
	for _, l := range losses {
		if l.Namespace == ns && !l.Minute.Before(from) && !l.Minute.After(at) {
			dropped += l.Dropped
		}
	}
	var reasons []string
	if since.After(from) {
		reasons = append(reasons, "events recorded since "+since.UTC().Format(time.RFC3339)+", the window starts earlier")
	}
	if dropped > 0 {
		reasons = append(reasons, fmt.Sprintf("%d events of the namespace dropped by the avalanche cap in the window", dropped))
	}
	if len(reasons) > 0 {
		return Family{Status: StatusPartial, Reason: strings.Join(reasons, "; "), Data: kept}
	}
	return Family{Status: StatusPresent, Data: kept}
}

func firstNamespace(obj Object, owner *Object) string {
	if obj.Namespace != "" {
		return obj.Namespace
	}
	if owner != nil {
		return owner.Namespace
	}
	return ""
}

// related reports whether an Event's object is the pictured object, its owner,
// or one of the owner's ReplicaSets, Jobs or pods. A pod belongs to the workload
// the cluster names; when it names none, the pod name decides.
func related(src Sources, kind, name string, obj Object, owner *Object) bool {
	if name == obj.Name {
		return true
	}
	w := workloadOf(obj, owner)
	if w == nil {
		return false
	}
	if name == w.Name {
		return true
	}
	if kind == "Pod" && src.PodOwner != nil {
		if ownerKind, ownerName, ok := src.PodOwner(firstNamespace(obj, owner), name); ok {
			return ownerKind == w.Kind && ownerName == w.Name
		}
	}
	return discovery.NamedAfter(w.Kind, w.Name, kind, name)
}

func changesFamily(src Sources, at time.Time, owner *Object) Family {
	if src.Changes == nil {
		return Family{Status: StatusAbsent, Reason: "no workload discovery"}
	}
	if owner == nil {
		return Family{Status: StatusAbsent, Reason: "the object is not a workload and has no owning workload to follow changes of"}
	}
	key := owner.Namespace + "/" + owner.Kind + "/" + owner.Name
	var out []discovery.Change
	for _, c := range src.Changes(at.Add(-7 * 24 * time.Hour)) {
		if c.Workload == key && !c.At.After(at) {
			out = append(out, c)
		}
	}
	return Family{Status: StatusPartial, Reason: "changes of image and spec generation (replicas included) kept since engine start; ConfigMap and Secret changes are not watched", Data: out}
}

// LogCounters is the logs family data: counters only, never raw lines.
type LogCounters struct {
	ErrorsPerMinute []logburst.Minute `json:"errorsPerMinute"`
	Templates       *Family           `json:"templates"`
}

func logsFamily(src Sources, at time.Time, owner *Object) Family {
	templates := &Family{Status: StatusAbsent, Reason: "message templates (Drain) are not built yet"}
	if src.Logs == nil || owner == nil {
		return Family{Status: StatusAbsent, Reason: "no OTLP log counter for this object", Data: LogCounters{Templates: templates}}
	}
	minutes := src.Logs.PerMinute(owner.Namespace+"/"+owner.Kind+"/"+owner.Name, at)
	if minutes == nil {
		return Family{Status: StatusAbsent, Reason: "no OTLP error record from this workload in the last 60 minutes (no OTLP logs, or no errors)", Data: LogCounters{Templates: templates}}
	}
	return Family{Status: StatusPartial, Reason: "error records per minute over the last 60 minutes; templates absent", Data: LogCounters{ErrorsPerMinute: minutes, Templates: templates}}
}

func tracesFamily(ctx context.Context, src Sources, at time.Time, owner *Object) Family {
	if src.Prometheus == nil || src.Services == nil {
		return Family{Status: StatusAbsent, Reason: "no trace service graph source"}
	}
	if owner == nil {
		return Family{Status: StatusAbsent, Reason: "the object is not a workload and has no owning workload in the call graph"}
	}
	services := src.Services(owner.Namespace + "/" + owner.Kind + "/" + owner.Name)
	if len(services) == 0 {
		return Family{Status: StatusAbsent, Reason: "the workload has no service in the call graph"}
	}
	var queries []namedQuery
	for _, svc := range services {
		if !labelValue.MatchString(svc) || !labelValue.MatchString(owner.Namespace) {
			continue
		}
		for _, side := range []string{"server", "client"} {
			// The namespace label is matched when the service graph sets it,
			// so a service of the same name in another namespace is left out.
			sel := side + `="` + svc + `",` + side + `_k8s_namespace_name=~"` + owner.Namespace + `|"`
			queries = append(queries,
				namedQuery{name: svc + " " + side + " calls/s", of: side, q: `sum by (client,server) (rate(traces_service_graph_request_total{` + sel + `}[5m]))`},
				namedQuery{name: svc + " " + side + " failed/s", of: side, q: `sum by (client,server) (rate(traces_service_graph_request_failed_total{` + sel + `}[5m]))`},
				namedQuery{name: svc + " " + side + " p95 seconds", of: side, q: `histogram_quantile(0.95, sum by (client,server,le) (rate(traces_service_graph_request_server_seconds_bucket{` + sel + `}[5m])))`})
		}
	}
	results, failed, series := rangeAll(ctx, src, at, queries)
	switch {
	case series == 0:
		return Family{Status: StatusAbsent, Reason: "no service graph series for this workload", Data: results}
	case failed > 0:
		return Family{Status: StatusPartial, Reason: fmt.Sprintf("%d of %d queries failed", failed, len(queries)), Data: results}
	}
	return Family{Status: StatusPresent, Data: results}
}
