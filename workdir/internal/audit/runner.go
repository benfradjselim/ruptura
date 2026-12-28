package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
)

const (
	// PassInterval is the time between two audit passes.
	PassInterval = 15 * time.Minute
	dailyEvery   = 24 * time.Hour
	weeklyEvery  = 7 * 24 * time.Hour
	passTimeout  = 10 * time.Minute
	maxNamedPods = 3
	gapEngine    = "engine failures"
	gapStarts    = "failed starts"
)

// ReportStore keeps reports, the ledger and the engine's own samples.
type ReportStore interface {
	SampleStore
	PutAuditReport(at time.Time, id string, data []byte) error
	AuditReport(id string) ([]byte, bool, error)
	LatestAuditReport(typ string) ([]byte, bool, error)
	PutAuditLedger(data []byte) error
	AuditLedger() ([]byte, bool, error)
}

// EngineFailures returns what the engine names now: detected failures as
// ongoing, live forecasts as risks.
type EngineFailures func(ctx context.Context) ([]Ongoing, []Risk, error)

// ImpactSource returns who a failure of each workload hits, and what could not
// be read to know it.
type ImpactSource func(ctx context.Context) (Impacts, []Gap)

// Writer publishes reports, such as RupturaReport objects.
type Writer interface {
	// Write publishes a report. Writing one again completes it.
	Write(ctx context.Context, r Report) error
	// Reports lists what this instance has published.
	Reports(ctx context.Context) ([]Published, error)
	Delete(ctx context.Context, id string) error
	// Prune deletes the oldest reports, above KeepReports.
	Prune(ctx context.Context) error
}

// Published is a report shown in the cluster, Empty when its content is
// missing.
type Published struct {
	ID    string
	Empty bool
}

// Logger receives what the runner has to say.
type Logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
}

// Runner runs the audit passes and writes the initial, daily and weekly
// reports.
type Runner struct {
	Kube    *Kube
	Prom    Prom
	PromURL string
	// FindProm, when set, gives PromURL and Prom at the start of Run.
	FindProm func(ctx context.Context) (string, Prom)
	Store    ReportStore
	Engine   EngineFailures
	Impact   ImpactSource
	// UnverifiedStarts names the pods whose failed start cannot be verified.
	UnverifiedStarts func() []string
	Writer           Writer
	Log              Logger
	Now              func() time.Time
	Discover         func(ctx context.Context) Discovery
	// Namespace is the one the engine runs in.
	Namespace string
	// Lang is the language of the first page, English when empty.
	Lang string
	// Scope is what the report covers, the whole cluster when empty.
	Scope ReportScope

	mu        sync.RWMutex
	latest    *Report
	discovery Discovery
	incidents incidentLog
	ledger    Ledger
	written   map[string]*Report
	pending   map[string][]Outcome
	// lastPass and deadlines are the time and the deadlines, shown or
	// withdrawn, of the previous pass, for holdReceding.
	lastPass  time.Time
	deadlines map[string]time.Time
	// publication is what the cluster shows of the reports.
	publication publication
}

// Latest returns the most recent pass, written or not.
func (r *Runner) Latest() (Report, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if r.latest == nil {
		return Report{}, false
	}
	return r.publication.withReportGap(*r.latest), true
}

// Run discovers the cluster, writes the initial report after the first pass,
// then runs a pass every PassInterval until ctx ends.
func (r *Runner) Run(ctx context.Context) {
	if r.Now == nil {
		r.Now = time.Now
	}
	r.restore()
	if r.FindProm != nil {
		r.PromURL, r.Prom = r.FindProm(ctx)
	}
	dctx, cancel := context.WithTimeout(ctx, DiscoverTimeout)
	if r.Discover != nil {
		r.discovery = r.Discover(dctx)
	} else {
		r.discovery = Discover(dctx, r.Kube, r.Prom, r.PromURL, r.Now())
	}
	cancel()
	if ctx.Err() != nil {
		return
	}
	r.Log.Info("audit: discovery done", "platform", r.discovery.Platform, "nodes", r.discovery.Nodes, "prometheus", r.discovery.PromURL != "", "depth", r.discovery.Depth.String(), "gaps", len(r.discovery.Gaps))
	ticker := time.NewTicker(PassInterval)
	defer ticker.Stop()
	for {
		r.Pass(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// restore loads the ledger and the last written reports, so a restart does
// not write a second initial report.
func (r *Runner) restore() {
	r.ledger, r.written, r.pending = NewLedger(), map[string]*Report{}, map[string][]Outcome{}
	if data, ok, err := r.Store.AuditLedger(); err == nil && ok {
		if l, valid := decodeLedger(data); valid {
			r.ledger = l
		} else {
			r.Log.Info("audit: ledger of an older version dropped, outcomes restart")
		}
	}
	if key := r.Scope.key(); r.ledger.Scope != key {
		r.Log.Info("audit: the report scope changed, outcomes and reports restart", "scope", key)
		r.ledger = NewLedger()
		r.ledger.Scope = key
		return
	}
	for _, typ := range []string{TypeInitial, TypeDaily, TypeWeekly} {
		if data, ok, err := r.Store.LatestAuditReport(typ); err == nil && ok {
			var rep Report
			if json.Unmarshal(data, &rep) == nil {
				r.written[typ] = &rep
			}
		}
	}
}

// Pass collects, evaluates, builds and, when due, writes a report.
func (r *Runner) Pass(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, passTimeout)
	defer cancel()
	now := r.Now()
	if r.Prom != nil {
		r.discovery.Depth = depth(ctx, r.Prom, now)
	}
	cluster, gaps := Collect(ctx, r.Kube, r.Prom, r.Store, r.discovery, now)
	scope := r.Scope.on(cluster)
	var live []Ongoing
	var forecasts []Risk
	if r.Engine != nil {
		var err error
		if live, forecasts, err = r.Engine(ctx); err != nil {
			gaps = append(gaps, Gap{What: gapEngine, Reason: err.Error()})
		}
	}
	if r.UnverifiedStarts != nil {
		gaps = append(gaps, startGaps(scope.pods(r.UnverifiedStarts()))...)
	}
	var impacts Impacts
	if r.Impact != nil {
		known, unread := r.Impact(ctx)
		impacts, gaps = known, append(gaps, unread...)
	}
	past, unread := r.incidents.read(ctx, r.Prom, r.discovery.Has[seriesRestarts], cluster)
	gaps = append(gaps, unread...)
	cluster.Stops = past.stops()
	risks, findings, ongoing := Evaluate(cluster)
	if r.Engine != nil {
		ongoing = dedupe(append(live, ongoing...))
		risks = append(risks, forecasts...)
	}
	risks, r.deadlines = holdReceding(risks, r.deadlines, r.lastPass, now)
	r.lastPass = now
	r.catchUp(ctx)
	typ, previous := r.due(now)
	if previous != nil && r.publication.unshown {
		typ = TypeInitial
	}
	r.mu.Lock()
	lastPass := r.latest
	r.mu.Unlock()
	in := Input{SelfNamespace: r.Namespace, Lang: r.Lang, PreviousPass: lastPass, OOMKills: oomKills(cluster), Incomplete: missesFailures(gaps), ID: reportID(typ, now), Type: passType(typ), Now: now, Coverage: r.coverage(gaps, cluster), Ongoing: ongoing, Risks: risks, Findings: findings, Cluster: cluster, Impacts: impacts, Incidents: newIncidents(past, ongoing), Previous: previous}
	report, ledger := Build(scope.apply(in), r.ledger)
	latest := report
	r.mu.Lock()
	r.ledger = pruneLedger(ledger, now)
	r.latest = &latest
	for _, k := range []string{TypeDaily, TypeWeekly} {
		r.pending[k] = append(r.pending[k], report.Outcomes.Items...)
	}
	r.mu.Unlock()
	r.saveLedger()
	if typ == "" || (typ == TypeDaily && report.Changes.Empty()) {
		return
	}
	report.Outcomes = summarize(r.pending[typ])
	r.write(ctx, report)
}

// due says which report the pass writes, if any, and the report it is
// compared with: the last written one for daily, the last weekly for weekly.
func (r *Runner) due(now time.Time) (string, *Report) {
	initial := r.written[TypeInitial]
	if initial == nil {
		return TypeInitial, nil
	}
	lastWeekly := r.written[TypeWeekly]
	if lastWeekly == nil {
		lastWeekly = initial
	}
	if now.Sub(lastWeekly.GeneratedAt) >= weeklyEvery {
		return TypeWeekly, lastWeekly
	}
	last := newest(initial, r.written[TypeDaily], r.written[TypeWeekly])
	if now.Sub(last.GeneratedAt) >= dailyEvery {
		return TypeDaily, last
	}
	return "", last
}

func (r *Runner) write(ctx context.Context, report Report) {
	data, err := json.Marshal(report)
	if err != nil {
		r.Log.Warn("audit: encode report", "err", err)
		return
	}
	if err := r.Store.PutAuditReport(report.GeneratedAt, report.ID, data); err != nil {
		r.Log.Warn("audit: store report", "err", err)
		return
	}
	r.mu.Lock()
	r.written[report.Type] = &report
	r.pending[report.Type] = nil
	if report.Type == TypeInitial || report.Type == TypeWeekly {
		r.pending[TypeDaily] = nil
	}
	r.mu.Unlock()
	r.Log.Info("audit: report stored", "id", report.ID, "ongoing", len(report.Ongoing), "risks", len(report.Risks), "findings", len(report.Findings))
	if r.Writer != nil {
		r.publication.unshown = false
		r.enqueue(report)
		r.publish(ctx)
	}
}

func (r *Runner) saveLedger() {
	r.mu.RLock()
	data, err := json.Marshal(r.ledger)
	r.mu.RUnlock()
	if err == nil {
		err = r.Store.PutAuditLedger(data)
	}
	if err != nil {
		r.Log.Warn("audit: save ledger", "err", err)
	}
}

func (r *Runner) coverage(passGaps []Gap, cluster Cluster) Coverage {
	d := r.discovery.after(passGaps, cluster)
	return Coverage{
		Platform: d.Platform, Version: d.Version, Cluster: d.Cluster, Nodes: d.Nodes,
		Prometheus: redactURL(d.PromURL), Retention: d.Retention,
		Seen: append([]string{}, d.Seen...), NotSeen: append(append(append([]Gap{}, d.Gaps...), historyGap(r.Prom != nil, d.Depth)...), newGaps(d.Gaps, passGaps)...),
	}
}

// newGaps returns the gaps of a pass that discovery has not already reported.
func newGaps(known, pass []Gap) []Gap {
	reported := make(map[string]bool, len(known))
	for _, g := range known {
		reported[g.What] = true
	}
	out := []Gap{}
	for _, g := range pass {
		if !reported[g.What] {
			out = append(out, g)
		}
	}
	return out
}

// historyGap says how much history Prometheus holds while it is under a day.
func historyGap(hasProm bool, depth time.Duration) []Gap {
	if !hasProm || depth >= 24*time.Hour {
		return nil
	}
	return []Gap{{What: "history", Reason: fmt.Sprintf("Prometheus holds %s; Ruptura keeps its own samples and gives deadlines once each target has enough", Human(depth))}}
}

// startGaps says which failed starts nobody can confirm.
func startGaps(pods []string) []Gap {
	if len(pods) == 0 {
		return nil
	}
	named := strings.Join(pods[:min(len(pods), maxNamedPods)], ", ")
	return []Gap{{What: gapStarts, Reason: fmt.Sprintf("the state of %d pod%s with a failed-start event could not be read, such as %s", len(pods), plural(len(pods)), named)}}
}

func newest(reports ...*Report) *Report {
	var out *Report
	for _, r := range reports {
		if r != nil && (out == nil || r.GeneratedAt.After(out.GeneratedAt)) {
			out = r
		}
	}
	return out
}

// passType is the type a report carries: the written type, or TypeAuditPass
// for a pass that is not written.
func passType(typ string) string {
	if typ == "" {
		return TypeAuditPass
	}
	return typ
}

// missesFailures reports whether a pass could not read what is failing.
func missesFailures(gaps []Gap) bool {
	for _, g := range gaps {
		if g.What == gapEngine || g.What == "pods" {
			return true
		}
	}
	return false
}

func reportID(typ string, now time.Time) string {
	if typ == "" {
		typ = "pass"
	}
	return fmt.Sprintf("%s-%s", typ, now.UTC().Format("20060102-1504"))
}

func dedupe(in []Ongoing) []Ongoing {
	seen := map[string]bool{}
	var out []Ongoing
	for _, o := range in {
		if !seen[o.Key()] {
			seen[o.Key()] = true
			out = append(out, o)
		}
	}
	return out
}

// ledgerKeep is how long scored predictions stay in the ledger.
const ledgerKeep = 30 * 24 * time.Hour

func pruneLedger(l Ledger, now time.Time) Ledger {
	out := Ledger{Predictions: map[string]Prediction{}, Open: l.Open, Since: l.Since, Results: l.recentResults(now), Scope: l.Scope}
	for k, p := range l.Predictions {
		if !p.Scored || now.Sub(p.FirstSeen) < ledgerKeep {
			out.Predictions[k] = p
		}
	}
	return out
}
