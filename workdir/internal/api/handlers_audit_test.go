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
