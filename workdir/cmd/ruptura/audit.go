package main

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/api"
	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/callgraph"
	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

const (
	auditEnv             = "RUPTURA_AUDIT"
	reportLangEnv        = "RUPTURA_REPORT_LANGUAGE"
	levelScopeEnv        = "RUPTURA_LEVEL_SCOPE"
	levelSelectorEnv     = "RUPTURA_LEVEL_SELECTOR"
	namespaceSelectorEnv = "RUPTURA_NAMESPACE_SELECTOR"
	instanceNameEnv      = "RUPTURA_INSTANCE_NAME"
	instanceUIDEnv       = "RUPTURA_INSTANCE_UID"
	namespaceFile        = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
	promProbeTimeout     = 5 * time.Second
	// impactWait is how long the first pass waits for the call graph.
	impactWait     = time.Minute
	impactPoll     = time.Second
	gapImpact      = "impact"
	gapImpactReads = "impact: "
)

// auditAPI serves the latest pass from the runner and stored reports. It has no
// runner at a scope without a report.
type auditAPI struct {
	runner *audit.Runner
	store  *storage.Store
}

func (a auditAPI) Latest() (audit.Report, bool) {
	if a.runner == nil {
		return audit.Report{}, false
	}
	return a.runner.Latest()
}

func (a auditAPI) AuditReport(id string) ([]byte, bool, error) { return a.store.AuditReport(id) }

// inClusterCreds is replaced in tests.
var inClusterCreds = discovery.InClusterCreds

// startAudit runs the reliability audit when the engine runs in a cluster, over
// every failure the engine names. It writes RupturaReport objects only when the operator names the instance.
func startAudit(ctx context.Context, store *storage.Store, failures func() []*api.FailureResult, graph func() callgraph.Graph, unverified func() []string) *auditAPI {
	if os.Getenv(auditEnv) == "false" {
		logger.Default.Info("reliability audit disabled", "env", auditEnv)
		return nil
	}
	if message := audit.NoReport(os.Getenv(levelScopeEnv)); message != "" {
		logger.Default.Info("reliability audit off", "reason", message)
		return &auditAPI{store: store}
	}
	base, token, client, err := inClusterCreds()
	if err != nil {
		logger.Default.Info("reliability audit skipped (not in-cluster)", "reason", err.Error())
		return nil
	}
	kube := audit.NewKube(base, token, client)
	runner := &audit.Runner{Kube: kube, Store: store, Log: logger.Default, Lang: reportLang(), Scope: reportScope(), Impact: impactSource(graph, impactWait), UnverifiedStarts: unverified,
		// Found in Run, not here: the engine opens its port after this returns.
		FindProm: func(ctx context.Context) (string, audit.Prom) { return auditPrometheus(ctx, kube) },
		Engine: func(context.Context) ([]audit.Ongoing, []audit.Risk, error) {
			ongoing, risks := engineToAudit(failures(), time.Now())
			return ongoing, risks, nil
		}}
	if ns, err := os.ReadFile(namespaceFile); err != nil {
		logger.Default.Warn("audit: own namespace not known, no RupturaReport is written", "err", err)
	} else {
		runner.Namespace = strings.TrimSpace(string(ns))
	}
	if name := os.Getenv(instanceNameEnv); name != "" && runner.Namespace != "" {
		runner.Writer = &audit.CRWriter{Kube: kube, Namespace: runner.Namespace, InstanceName: name, InstanceUID: os.Getenv(instanceUIDEnv)}
	}
	go runner.Run(ctx)
	return &auditAPI{runner: runner, store: store}
}

// reportLang is the language set for the report, English when none is or when
// it is unknown.
func reportLang() string {
	lang := os.Getenv(reportLangEnv)
	if lang == "" {
		return audit.LangEnglish
	}
	if !audit.ValidLang(lang) {
		logger.Default.Warn("audit: unknown report language, English is used", "env", reportLangEnv, "value", lang)
		return audit.LangEnglish
	}
	return lang
}

// reportScope is what the report covers: the level scope of the instance, the
// whole cluster when none is set or when it is unknown.
func reportScope() audit.ReportScope {
	level := cmp.Or(os.Getenv(levelScopeEnv), audit.ReportCluster)
	if !slices.Contains([]string{audit.ReportNamespace, audit.ReportNode, audit.ReportCluster}, level) {
		logger.Default.Warn("audit: unknown scope, the report covers the cluster", "env", levelScopeEnv, "value", level)
		level = audit.ReportCluster
	}
	return audit.ReportScope{Level: level, Namespaces: api.ParseSelector(os.Getenv(namespaceSelectorEnv)), Workloads: api.ParseSelector(os.Getenv(levelSelectorEnv))}
}

// auditPrometheus uses the declared endpoint, else looks for a Prometheus
// service on vanilla Kubernetes.
func auditPrometheus(ctx context.Context, kube *audit.Kube) (string, audit.Prom) {
	if url := os.Getenv("RUPTURA_THANOS_URL"); url != "" {
		source, err := sources.NewPrometheus(prometheusConfig(url))
		if err != nil {
			logger.Default.Warn("reliability audit: Prometheus client", "err", err)
			return url, nil
		}
		return url, source
	}
	dctx, cancel := context.WithTimeout(ctx, audit.DiscoverTimeout)
	defer cancel()
	url := audit.FindPrometheus(dctx, kube, func(url string) bool {
		pctx, cancel := context.WithTimeout(dctx, promProbeTimeout)
		defer cancel()
		var info map[string]any
		return sources.NewThanos(url, "", &http.Client{Timeout: promProbeTimeout}).GetJSON(pctx, "/api/v1/status/buildinfo", &info) == nil
	})
	if url == "" {
		return "", nil
	}
	logger.Default.Info("reliability audit: Prometheus found", "url", url)
	return url, sources.NewThanos(url, "", nil)
}

// impactSource reads who uses each workload from the call graph. It waits up to
// wait for a graph not built yet, so the first report has its impacts.
func impactSource(graph func() callgraph.Graph, wait time.Duration) audit.ImpactSource {
	return func(ctx context.Context) (audit.Impacts, []audit.Gap) {
		if graph == nil {
			return nil, []audit.Gap{{What: gapImpact, Reason: "the call graph is disabled"}}
		}
		ctx, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		known := graph()
		for known.BuiltAt.IsZero() {
			select {
			case <-ctx.Done():
				return nil, []audit.Gap{{What: gapImpact, Reason: "workloads and services could not be listed"}}
			case <-time.After(impactPoll):
				known = graph()
			}
		}
		return impactsByWorkload(known.Impacts()), unreadGaps(known.Unread)
	}
}

func unreadGaps(unread map[string]string) []audit.Gap {
	var gaps []audit.Gap
	for _, what := range slices.Sorted(maps.Keys(unread)) {
		gaps = append(gaps, audit.Gap{What: gapImpactReads + what, Reason: unread[what]})
	}
	return gaps
}

// impactsByWorkload keys impacts as the audit names workloads. Two workloads of
// different kinds with one name cannot be told apart: neither gets an impact.
func impactsByWorkload(byID map[string][]string) audit.Impacts {
	seen := map[string]int{}
	for id := range byID {
		seen[audit.WorkloadRef(id)]++
	}
	out := audit.Impacts{}
	for id, impact := range byID {
		if ref := audit.WorkloadRef(id); seen[ref] == 1 {
			out[ref] = impact
		}
	}
	return out
}

// unverifiedStarts names the pods whose failed start cannot be verified, nil
// when failure modes are off.
func unverifiedStarts(tracker *failuremodes.Tracker) func() []string {
	if tracker == nil {
		return nil
	}
	return func() []string { return tracker.UnverifiedStarts(time.Now()) }
}

// engineToAudit maps the engine's failures: detected ones are ongoing, live
// forecasts are ready risks with their deadline.
func engineToAudit(failures []*api.FailureResult, now time.Time) ([]audit.Ongoing, []audit.Risk) {
	var ongoing []audit.Ongoing
	var risks []audit.Risk
	for _, f := range failures {
		if f.Kind != "predicted" || f.ETASeconds <= 0 {
			ongoing = append(ongoing, audit.Ongoing{Card: f.FailureMode, Level: f.Level, Target: f.Target, Workload: audit.WorkloadRef(f.Workload), Kind: f.Kind,
				State: f.State, Action: f.RecommendedAction, Evidence: f.Evidence})
			continue
		}
		deadline := now.Add(time.Duration(f.ETASeconds) * time.Second)
		risk := audit.Risk{ID: "LIVE", Level: f.Level, Target: f.Target, Workload: audit.WorkloadRef(f.Workload), Card: f.FailureMode,
			Severity: audit.SeverityCritical, Summary: "live forecast of the engine", Deadline: &deadline,
			DeadlineMin: after(now, f.ETAEarlySeconds), DeadlineMax: after(now, f.ETALateSeconds),
			Calibration: audit.Ready, Confidence: liveConfidence(f.Confidence), Action: f.RecommendedAction}
		for _, e := range f.Evidence {
			risk.Evidence = append(risk.Evidence, audit.Evidence{Value: e})
		}
		risks = append(risks, risk)
	}
	return ongoing, risks
}

// after is now plus seconds, nil when the engine gives none.
func after(now time.Time, seconds int) *time.Time {
	if seconds <= 0 {
		return nil
	}
	at := now.Add(time.Duration(seconds) * time.Second)
	return &at
}

func liveConfidence(c float64) string {
	switch {
	case c >= 0.9:
		return audit.ConfidenceHigh
	case c >= 0.7:
		return audit.ConfidenceMedium
	default:
		return audit.ConfidenceLow
	}
}
