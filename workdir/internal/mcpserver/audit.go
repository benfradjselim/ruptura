package mcpserver

import (
	"context"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// AuditFinding is one entry of the reliability audit report, flattened.
type AuditFinding struct {
	Section     string `json:"section" jsonschema:"ongoing (failure already there), deadline (risk with an estimated date) or configuration (no date)"`
	ID          string `json:"id,omitempty"`
	Level       string `json:"level"`
	Target      string `json:"target"`
	Card        string `json:"card"`
	Severity    string `json:"severity,omitempty"`
	Summary     string `json:"summary,omitempty"`
	Deadline    string `json:"deadline,omitempty" jsonschema:"estimated date, RFC 3339; empty while calibrating or for configuration findings"`
	Confidence  string `json:"confidence,omitempty"`
	Calibration string `json:"calibration,omitempty" jsonschema:"calibrating (not enough history yet, see readyAt) or ready"`
	ReadyAt     string `json:"readyAt,omitempty"`
	Action      string `json:"action"`
	// Advice is what stands behind the action.
	Advice       *AuditAdvice `json:"advice,omitempty"`
	Impact       []string     `json:"impact,omitempty" jsonschema:"who the failure hits, from observed or configured calls, Routes and Ingresses; a Service alone only exposes the workload"`
	ImpactProven bool         `json:"impactProven" jsonschema:"false means the impact is not established, not that there is none"`
	// Scope is who can act on it.
	Scope            string `json:"scope,omitempty" jsonschema:"platform (cluster administrators) or tenant"`
	Acknowledged     bool   `json:"acknowledged,omitempty" jsonschema:"the owner marked it as known; it is still counted"`
	AcknowledgedNote string `json:"acknowledgedNote,omitempty"`
}

// AuditAdvice is what stands behind an action.
type AuditAdvice struct {
	Cause            string  `json:"cause" jsonschema:"probable cause, or that it is not proven"`
	Command          string  `json:"command" jsonschema:"read-only command to look first"`
	Effect           string  `json:"effect" jsonschema:"what to expect from the action"`
	PeakRatio        float64 `json:"peakRatio,omitempty" jsonschema:"highest memory peak over the limit"`
	HeadroomFactor   float64 `json:"headroomFactor,omitempty"`
	RecommendedLimit string  `json:"recommendedLimit,omitempty" jsonschema:"left out when the real need is unknown"`
}

// auditReport mirrors the fields of /api/v2/audit/report the tools read.
type auditReport struct {
	// Message is why the scope of the instance has no report; the rest is empty.
	Message       string                    `json:"message"`
	SchemaVersion string                    `json:"schemaVersion"`
	CountsByScope map[string]map[string]int `json:"countsByScope"`
	ID            string                    `json:"id"`
	Type          string                    `json:"type"`
	GeneratedAt   string                    `json:"generatedAt"`
	FirstPage     map[string]any            `json:"firstPage"`
	Coverage      map[string]any            `json:"coverage"`
	Ongoing       []auditOngoing            `json:"ongoing"`
	Risks         []auditRisk               `json:"risks"`
	Findings      []auditRisk               `json:"findings"`
	Incidents     struct {
		From  string          `json:"from"`
		To    string          `json:"to"`
		Items []AuditIncident `json:"items"`
	} `json:"incidents"`
	Platform struct {
		Counts map[string]int `json:"counts"`
	} `json:"platform"`
	Ruptura struct {
		Ongoing   []auditOngoing  `json:"ongoing"`
		Risks     []auditRisk     `json:"risks"`
		Findings  []auditRisk     `json:"findings"`
		Incidents []AuditIncident `json:"incidents"`
	} `json:"ruptura"`
	Changes  map[string]any `json:"changes"`
	Outcomes map[string]any `json:"outcomes"`
}

type auditOngoing struct {
	Card             string       `json:"card"`
	Level            string       `json:"level"`
	Target           string       `json:"target"`
	Action           string       `json:"action"`
	Advice           *AuditAdvice `json:"advice"`
	Impact           []string     `json:"impact"`
	ImpactProven     bool         `json:"impactProven"`
	Scope            string       `json:"scope"`
	Acknowledged     bool         `json:"acknowledged"`
	AcknowledgedNote string       `json:"acknowledgedNote"`
}

type auditRisk struct {
	ID               string       `json:"id"`
	Level            string       `json:"level"`
	Target           string       `json:"target"`
	Card             string       `json:"card"`
	Severity         string       `json:"severity"`
	Summary          string       `json:"summary"`
	Deadline         string       `json:"deadline"`
	Confidence       string       `json:"confidence"`
	Calibration      string       `json:"calibration"`
	ReadyAt          string       `json:"readyAt"`
	Action           string       `json:"action"`
	Advice           *AuditAdvice `json:"advice"`
	Impact           []string     `json:"impact"`
	ImpactProven     bool         `json:"impactProven"`
	Scope            string       `json:"scope"`
	Acknowledged     bool         `json:"acknowledged"`
	AcknowledgedNote string       `json:"acknowledgedNote"`
}

// AuditReport returns the latest reliability audit report.
func (e *Engine) AuditReport(ctx context.Context) (auditReport, error) {
	var out auditReport
	err := e.get(ctx, "/api/v2/audit/report", &out)
	return out, err
}

// AuditIncident is every failure of one type on one workload over the period.
type AuditIncident struct {
	Workload     string `json:"workload"`
	Level        string `json:"level"`
	Type         string `json:"type"`
	Count        int    `json:"count"`
	Confirmed    int    `json:"confirmed" jsonschema:"for how many of them the reason was read"`
	First        string `json:"first"`
	Last         string `json:"last"`
	StillFailing bool   `json:"stillFailing"`
	Cause        string `json:"cause,omitempty"`
	CauseProven  bool   `json:"causeProven"`
	Scope        string `json:"scope,omitempty" jsonschema:"platform or tenant"`
}

// ReportOutput is the latest report: summary counts, coverage and changes.
type ReportOutput struct {
	Message        string                    `json:"message,omitempty" jsonschema:"why there is no report at the scope of the instance; every other field is then empty"`
	SchemaVersion  string                    `json:"schemaVersion"`
	CountsByScope  map[string]map[string]int `json:"countsByScope" jsonschema:"risks and findings per rule, by who can act: platform or tenant"`
	ID             string                    `json:"id"`
	Type           string                    `json:"type" jsonschema:"initial, daily or weekly, or audit-pass for the pass every 15 minutes"`
	GeneratedAt    string                    `json:"generatedAt"`
	Ongoing        int                       `json:"ongoing" jsonschema:"failures already there"`
	Incidents      []AuditIncident           `json:"incidents" jsonschema:"what failed over the period, latest first, at most 50"`
	IncidentsTotal int                       `json:"incidentsTotal"`
	IncidentsFrom  string                    `json:"incidentsFrom,omitempty" jsonschema:"start of the period covered, absent without history"`
	IncidentsTo    string                    `json:"incidentsTo"`
	Deadlines      int                       `json:"deadlines" jsonschema:"risks with an estimated date, ready or calibrating"`
	Findings       int                       `json:"configurationFindings"`
	Platform       map[string]int            `json:"platformFindings" jsonschema:"configuration findings on the platform, counted per rule: no action is advised and list_findings leaves them out"`
	FirstPage      map[string]any            `json:"firstPage" jsonschema:"the audit in plain words: state, what to do first, incidents, upcoming risks, forecast results, what was not checked"`
	Coverage       map[string]any            `json:"coverage" jsonschema:"what Ruptura sees, what it does not and why, and the calibration state"`
	Changes        map[string]any            `json:"changes"`
	Outcomes       map[string]any            `json:"outcomes" jsonschema:"predicted, late, missed and not happened"`
}

// FindingsInput selects audit entries.
type FindingsInput struct {
	Section string `json:"section,omitempty" jsonschema:"only ongoing, deadline or configuration"`
	Level   string `json:"level,omitempty" jsonschema:"only workload, node, namespace or cluster"`
	Limit   int    `json:"limit,omitempty" jsonschema:"most entries to return, 50 by default, at most 200"`
}

// FindingsOutput is a page of audit entries, in report order.
type FindingsOutput struct {
	Message  string         `json:"message,omitempty" jsonschema:"why there is no report at the scope of the instance; there are then no findings to list"`
	Matched  int            `json:"matched"`
	Findings []AuditFinding `json:"findings"`
}

func addAuditTools(server *mcp.Server, engine *Engine, readOnly *mcp.ToolAnnotations) {
	mcp.AddTool(server, &mcp.Tool{Name: "get_latest_report", Title: "Latest reliability audit report", Annotations: readOnly,
		Description: "Summary of the latest reliability audit: how many failures are already there, the incidents of the period, risks with an estimated date, configuration findings, what Ruptura sees of the cluster, changes since the previous report and the predicted, missed and not happened balance."},
		func(ctx context.Context, _ *mcp.CallToolRequest, _ Empty) (*mcp.CallToolResult, ReportOutput, error) {
			r, err := engine.AuditReport(ctx)
			if err != nil {
				return nil, ReportOutput{}, err
			}
			for _, m := range []*map[string]any{&r.FirstPage, &r.Coverage, &r.Changes, &r.Outcomes} {
				if *m == nil {
					*m = map[string]any{}
				}
			}
			if r.Platform.Counts == nil {
				r.Platform.Counts = map[string]int{}
			}
			if r.CountsByScope == nil {
				r.CountsByScope = map[string]map[string]int{}
			}
			incidents := slices.Concat([]AuditIncident{}, r.Incidents.Items, r.Ruptura.Incidents)
			return nil, ReportOutput{Message: r.Message, SchemaVersion: r.SchemaVersion, CountsByScope: r.CountsByScope, Incidents: incidents[:min(len(incidents), defaultLimit)], IncidentsTotal: len(incidents), IncidentsFrom: r.Incidents.From, IncidentsTo: r.Incidents.To, ID: r.ID, Type: r.Type, GeneratedAt: r.GeneratedAt, Ongoing: len(r.Ongoing) + len(r.Ruptura.Ongoing),
				Deadlines: len(r.Risks) + len(r.Ruptura.Risks), Findings: len(r.Findings) + len(r.Ruptura.Findings), Platform: r.Platform.Counts, FirstPage: r.FirstPage, Coverage: r.Coverage, Changes: r.Changes, Outcomes: r.Outcomes}, nil
		})

	mcp.AddTool(server, &mcp.Tool{Name: "list_findings", Title: "List audit findings", Annotations: readOnly,
		Description: "Entries of the latest reliability audit, in report order: failures already there, then risks with an estimated date (earliest first), then configuration findings. A calibrating risk has no date yet and says when it will."},
		func(ctx context.Context, _ *mcp.CallToolRequest, in FindingsInput) (*mcp.CallToolResult, FindingsOutput, error) {
			r, err := engine.AuditReport(ctx)
			if err != nil {
				return nil, FindingsOutput{}, err
			}
			all := flatten(r)
			page, matched := selectFindings(all, in)
			return nil, FindingsOutput{Message: r.Message, Matched: matched, Findings: page}, nil
		})
}

func flatten(r auditReport) []AuditFinding {
	var out []AuditFinding
	for _, o := range slices.Concat(r.Ongoing, r.Ruptura.Ongoing) {
		out = append(out, AuditFinding{Section: "ongoing", Level: o.Level, Target: o.Target, Card: o.Card, Action: o.Action, Advice: o.Advice,
			Impact: o.Impact, ImpactProven: o.ImpactProven, Scope: o.Scope, Acknowledged: o.Acknowledged, AcknowledgedNote: o.AcknowledgedNote})
	}
	for _, section := range []struct {
		name  string
		risks []auditRisk
	}{{"deadline", slices.Concat(r.Risks, r.Ruptura.Risks)}, {"configuration", slices.Concat(r.Findings, r.Ruptura.Findings)}} {
		for _, k := range section.risks {
			out = append(out, AuditFinding{Section: section.name, ID: k.ID, Level: k.Level, Target: k.Target, Card: k.Card,
				Severity: k.Severity, Summary: k.Summary, Deadline: k.Deadline, Confidence: k.Confidence,
				Calibration: k.Calibration, ReadyAt: k.ReadyAt, Action: k.Action, Advice: k.Advice,
				Impact: k.Impact, ImpactProven: k.ImpactProven, Scope: k.Scope, Acknowledged: k.Acknowledged, AcknowledgedNote: k.AcknowledgedNote})
		}
	}
	return out
}

func selectFindings(all []AuditFinding, in FindingsInput) ([]AuditFinding, int) {
	limit := in.Limit
	if limit <= 0 {
		limit = defaultLimit
	}
	if limit > maxLimit {
		limit = maxLimit
	}
	out := []AuditFinding{}
	matched := 0
	for _, f := range all {
		if (in.Section != "" && !strings.EqualFold(f.Section, in.Section)) || (in.Level != "" && !strings.EqualFold(f.Level, in.Level)) {
			continue
		}
		matched++
		if len(out) < limit {
			out = append(out, f)
		}
	}
	return out, matched
}
