package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benfradjselim/ruptura/internal/audit"
)

type fakeAudit struct {
	report *audit.Report
	stored map[string]string
}

func (f fakeAudit) Latest() (audit.Report, bool) {
	if f.report == nil {
		return audit.Report{}, false
	}
	return *f.report, true
}

func (f fakeAudit) AuditReport(id string) ([]byte, bool, error) {
	data, ok := f.stored[id]
	return []byte(data), ok, nil
}

// At pod or workload scope there is no report: every reader gets the reason,
// and the reports written before stay readable.
func TestAuditEndpoints_NoReportAtWorkloadScope(t *testing.T) {
	const message = "No audit report at workload scope. Set scope to namespace, node or cluster."
	stored := map[string]string{"daily-20261217-1200": `{"id":"daily-20261217-1200","generatedAt":"2026-12-17T12:00:00Z"}`}
	cases := []struct {
		name, scope, path, contentType, body string
		status                               int
	}{
		{"report", "workload", "/api/v2/audit/report", "application/json", `{"scope":"workload","message":"` + message + `"}`, http.StatusOK},
		{"report in French", "workload", "/api/v2/audit/report?lang=fr", "application/json", message, http.StatusOK},
		{"markdown", "workload", "/api/v2/audit/report.md", "text/markdown", message, http.StatusOK},
		{"pod scope", "pod", "/api/v2/audit/report", "application/json", "No audit report at pod scope.", http.StatusOK},
		{"report written before", "workload", "/api/v2/audit/reports/daily-20261217-1200", "application/json", `"generatedAt":"2026-12-17T12:00:00Z"`, http.StatusOK},
		{"namespace scope has reports", "namespace", "/api/v2/audit/report", "application/json", "first pass", http.StatusServiceUnavailable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &Handlers{apiKey: "k"}
			h.SetLevelScope(c.scope)
			h.SetAudit(fakeAudit{stored: stored})
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			req.Header.Set("Authorization", "Bearer k")
			h.NewRouter().ServeHTTP(rec, req)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.body) || !strings.HasPrefix(rec.Header().Get("Content-Type"), c.contentType) {
				t.Fatalf("status %d type %s body %s", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
			}
		})
	}
}

func TestAuditEndpoints(t *testing.T) {
	report := &audit.Report{ID: "initial-20261216-1200", Type: audit.TypeInitial,
		Risks: []audit.Risk{{ID: "N1", Level: audit.LevelNode, Target: "n1:/var", Calibration: audit.Calibrating}}}
	french := &audit.Report{ID: "initial-20261216-1200", Type: audit.TypeInitial, FirstPage: audit.FirstPage{Lang: audit.LangFrench}}
	cases := []struct {
		name   string
		source AuditSource
		path   string
		status int
		body   string
	}{
		{"not running", nil, "/api/v2/audit/report", http.StatusServiceUnavailable, "not running"},
		{"first pass pending", fakeAudit{}, "/api/v2/audit/report", http.StatusServiceUnavailable, "first pass"},
		{"latest", fakeAudit{report: report}, "/api/v2/audit/report", http.StatusOK, `"calibration":"calibrating"`},
		{"markdown", fakeAudit{report: report}, "/api/v2/audit/report.md", http.StatusOK, "## Risks with a deadline"},
		{"French page", fakeAudit{report: report}, "/api/v2/audit/report?lang=fr", http.StatusOK, `"lang":"fr"`},
		{"French markdown", fakeAudit{report: report}, "/api/v2/audit/report.md?lang=fr", http.StatusOK, "AUDIT DE FIABILITÉ"},
		{"English when nothing is set", fakeAudit{report: report}, "/api/v2/audit/report", http.StatusOK, `"lang":"en"`},
		{"English markdown when nothing is set", fakeAudit{report: report}, "/api/v2/audit/report.md", http.StatusOK, "# RELIABILITY AUDIT"},
		{"language of the instance", fakeAudit{report: french}, "/api/v2/audit/report", http.StatusOK, `"lang":"fr"`},
		{"markdown in the language of the instance", fakeAudit{report: french}, "/api/v2/audit/report.md", http.StatusOK, "AUDIT DE FIABILITÉ"},
		{"the request wins over the instance", fakeAudit{report: french}, "/api/v2/audit/report?lang=en", http.StatusOK, `"lang":"en"`},
		{"unknown language", fakeAudit{report: report}, "/api/v2/audit/report.md?lang=xx", http.StatusBadRequest, "use en or fr"},
		{"by id", fakeAudit{stored: map[string]string{"daily-20261217-1200": `{"id":"daily-20261217-1200"}`}}, "/api/v2/audit/reports/daily-20261217-1200", http.StatusOK, `"id":"daily-20261217-1200"`},
		{"unknown id", fakeAudit{}, "/api/v2/audit/reports/daily-20261217-1200", http.StatusNotFound, "no report"},
		{"bad id", fakeAudit{}, "/api/v2/audit/reports/Daily-x", http.StatusBadRequest, "invalid"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &Handlers{apiKey: "k"}
			if c.source != nil {
				h.SetAudit(c.source)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, c.path, nil)
			req.Header.Set("Authorization", "Bearer k")
			h.NewRouter().ServeHTTP(rec, req)
			if rec.Code != c.status || !strings.Contains(rec.Body.String(), c.body) {
				t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
			}
		})
	}
}
