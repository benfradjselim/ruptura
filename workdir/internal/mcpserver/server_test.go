package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func fakeEngine(t *testing.T) *httptest.Server {
	t.Helper()
	routes := map[string]any{
		"/api/v2/failures":  sample,
		"/api/v2/callgraph": map[string]any{"edges": []Edge{{From: "shop/frontend", To: "shop/api", Source: "traces", CallsPerMinute: 84}}},
		"/api/v2/coverage":  Coverage{Watched: 10, Protected: 8, Uncovered: 2, Unprotected: []string{"shop/legacy"}},
		"/api/v2/health":    map[string]any{"status": "ready", "version": "8.7.11", "edition": "community"},
		"/api/v2/audit/report": map[string]any{"id": "initial-20261216-1200", "type": "initial", "generatedAt": "2026-12-16T12:00:00Z",
			"coverage":  map[string]any{"calibration": "calibrating: 50 % of targets have enough history"},
			"incidents": map[string]any{"from": "2026-12-01T00:00:00Z", "to": "2026-12-16T12:00:00Z", "items": []map[string]any{{"workload": "shop/api", "type": "out of memory kill", "count": 60, "causeProven": true}}},
			"ongoing":   []map[string]any{{"card": "crash-loop", "level": "workload", "target": "shop/api", "action": "read logs"}},
			"risks": []map[string]any{{"id": "N1", "level": "node", "target": "n1:/var", "card": "node-filesystem-filling", "deadline": "2026-12-18T09:00:00Z", "calibration": "ready", "action": "clean", "impact": []string{"shop/api calls it"}, "impactProven": true, "advice": map[string]any{"cause": "logs", "command": "oc describe node n1", "effect": "levels off"}},
				{"id": "NS1", "level": "namespace", "target": "shop/q/pods", "card": "resource-quota-exhausted", "calibration": "calibrating", "readyAt": "2026-12-16T18:00:00Z", "action": "raise"}},
			"findings": []map[string]any{{"id": "C1", "level": "cluster", "target": "shop/db", "card": "pdb-blocks-drain", "action": "allow one"}}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		body, ok := routes[r.URL.Path]
		if !ok || r.Method != http.MethodGet {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func connect(t *testing.T, engine *Engine) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	if _, err := New(engine, "test").Connect(ctx, serverSide, nil); err != nil {
		t.Fatalf("server connect: %v", err)
	}
	session, err := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = session.Close() })
	return session
}

func call(t *testing.T, session *mcp.ClientSession, name string, args map[string]any, into any) *mcp.CallToolResult {
	t.Helper()
	res, err := session.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if into != nil && !res.IsError {
		raw, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(raw, into); err != nil {
			t.Fatalf("%s structured content: %v", name, err)
		}
	}
	return res
}

func TestToolsAreReadOnlyAndCommunityOnly(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "test-key"))
	tools, err := session.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("tool %s is not marked read-only", tool.Name)
		}
	}
	sort.Strings(names)
	want := []string{"coverage", "engine_status", "failures_for", "get_latest_report", "impact_of", "list_failures", "list_findings"}
	if len(names) != len(want) {
		t.Fatalf("tools = %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("tools = %v, want %v", names, want)
		}
	}
}

func TestListFailuresTool(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "test-key"))
	var out ListOutput
	call(t, session, "list_failures", map[string]any{"namespace": "shop", "within_minutes": 15}, &out)
	if out.Matched != 3 || len(out.Failures) != 3 || out.Failures[0].FailureMode != "saturation" {
		t.Fatalf("list_failures = %+v", out)
	}
}

func TestImpactTool(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "test-key"))
	var out ImpactOutput
	call(t, session, "impact_of", map[string]any{"name": "api"}, &out)
	if len(out.Callers) != 1 || out.Callers[0].CallsPerMinute != 84 || len(out.Callees) != 0 || len(out.Failures) != 2 {
		t.Fatalf("impact_of = %+v", out)
	}
}

func TestCoverageAndStatusTools(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "test-key"))
	var coverage Coverage
	call(t, session, "coverage", nil, &coverage)
	if coverage.Protected != 8 || len(coverage.Unprotected) != 1 {
		t.Fatalf("coverage = %+v", coverage)
	}
	var status StatusOutput
	call(t, session, "engine_status", nil, &status)
	if status.Engine["version"] != "8.7.11" || status.Edition == "" {
		t.Fatalf("engine_status = %+v", status)
	}
}

func TestEngineErrorIsAToolError(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "wrong-key"))
	res := call(t, session, "list_failures", nil, nil)
	if !res.IsError {
		t.Fatal("an engine refusal was not reported as a tool error")
	}
}

func TestEngineTooLarge(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("["))
		chunk := make([]byte, 1<<20)
		for i := range chunk {
			chunk[i] = ' '
		}
		for i := 0; i < 17; i++ {
			_, _ = w.Write(chunk)
		}
	}))
	defer srv.Close()
	_, err := NewEngine(srv.URL, "k").Failures(context.Background())
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("err = %v, want a size error", err)
	}
}

func TestAuditTools(t *testing.T) {
	session := connect(t, NewEngine(fakeEngine(t).URL, "test-key"))
	var report ReportOutput
	call(t, session, "get_latest_report", nil, &report)
	if report.Type != "initial" || report.Ongoing != 1 || report.Deadlines != 2 || report.Findings != 1 || report.Changes == nil {
		t.Fatalf("get_latest_report = %+v", report)
	}
	if report.IncidentsTotal != 1 || report.Incidents[0].Count != 60 || !report.Incidents[0].CauseProven || report.IncidentsFrom == "" {
		t.Fatalf("incidents = %+v", report.Incidents)
	}
	var all FindingsOutput
	call(t, session, "list_findings", nil, &all)
	if all.Matched != 4 || all.Findings[0].Section != "ongoing" || all.Findings[3].Section != "configuration" {
		t.Fatalf("list_findings = %+v", all)
	}
	if a := all.Findings[1].Advice; a == nil || a.Command != "oc describe node n1" {
		t.Fatalf("advice = %+v", a)
	}
	if f := all.Findings[1]; !f.ImpactProven || len(f.Impact) != 1 {
		t.Fatalf("impact = %v, proven %v", f.Impact, f.ImpactProven)
	}
	var calibrating FindingsOutput
	call(t, session, "list_findings", map[string]any{"section": "deadline", "level": "namespace"}, &calibrating)
	if calibrating.Matched != 1 || calibrating.Findings[0].Calibration != "calibrating" || calibrating.Findings[0].Deadline != "" {
		t.Fatalf("list_findings filtered = %+v", calibrating)
	}
}
