package main

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/benfradjselim/ruptura/internal/audit"
	"github.com/benfradjselim/ruptura/internal/callgraph"
	"github.com/benfradjselim/ruptura/internal/discovery"
	"github.com/benfradjselim/ruptura/internal/mcpserver"
	"github.com/benfradjselim/ruptura/internal/sources"
	"github.com/benfradjselim/ruptura/internal/storage"
	"github.com/benfradjselim/ruptura/pkg/logger"
)

const (
	auditEnv          = "RUPTURA_AUDIT"
	instanceNameEnv   = "RUPTURA_INSTANCE_NAME"
	instanceUIDEnv    = "RUPTURA_INSTANCE_UID"
	namespaceFile     = "/var/run/secrets/kubernetes.io/serviceaccount/namespace"
	promProbeTimeout  = 5 * time.Second
	engineFailuresTTL = 30 * time.Second
	// impactWait is how long the first pass waits for the call graph.
	impactWait     = time.Minute
	impactPoll     = time.Second
	gapImpact      = "impact"
	gapImpactReads = "impact: "
)

// auditAPI serves the latest pass from the runner and stored reports.
type auditAPI struct {
	runner *audit.Runner
	store  *storage.Store
}

func (a auditAPI) Latest() (audit.Report, bool) { return a.runner.Latest() }

func (a auditAPI) AuditReport(id string) ([]byte, bool, error) { return a.store.AuditReport(id) }

// startAudit runs the predictive audit when the engine runs in a cluster. It
// writes RupturaReport objects only when the operator names the instance.
func startAudit(ctx context.Context, store *storage.Store, port int, apiKey string, graph func() callgraph.Graph) *auditAPI {
	if os.Getenv(auditEnv) == "false" {
		logger.Default.Info("predictive audit disabled", "env", auditEnv)
		return nil
	}
	base, token, client, err := discovery.InClusterCreds()
	if err != nil {
		logger.Default.Info("predictive audit skipped (not in-cluster)", "reason", err.Error())
		return nil
	}
	kube := audit.NewKube(base, token, client)
	promURL, prom := auditPrometheus(ctx, kube)
	engine := mcpserver.NewEngine(fmt.Sprintf("http://127.0.0.1:%d", port), apiKey)
	runner := &audit.Runner{Kube: kube, Prom: prom, PromURL: promURL, Store: store, Log: logger.Default, Impact: impactSource(graph, impactWait),
		Engine: func(ctx context.Context) ([]audit.Ongoing, []audit.Risk, error) {
			ctx, cancel := context.WithTimeout(ctx, engineFailuresTTL)
			defer cancel()
			failures, err := engine.Failures(ctx)
			if err != nil {
				return nil, nil, err
			}
			ongoing, risks := engineToAudit(failures, time.Now())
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

// auditPrometheus uses the declared endpoint, else looks for a Prometheus
// service on vanilla Kubernetes.
func auditPrometheus(ctx context.Context, kube *audit.Kube) (string, audit.Prom) {
	if url := os.Getenv("RUPTURA_THANOS_URL"); url != "" {
		source, err := sources.NewPrometheus(prometheusConfig(url))
		if err != nil {
			logger.Default.Warn("predictive audit: Prometheus client", "err", err)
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
	logger.Default.Info("predictive audit: Prometheus found", "url", url)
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

// engineToAudit maps the engine's failures: detected ones are ongoing, live
// forecasts are ready risks with their deadline.
func engineToAudit(failures []mcpserver.Failure, now time.Time) ([]audit.Ongoing, []audit.Risk) {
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
