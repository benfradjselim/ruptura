package api

import (
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/gorilla/mux"

	"github.com/benfradjselim/ruptura/internal/audit"
)

// AuditSource gives the latest predictive audit pass and stored reports.
type AuditSource interface {
	Latest() (audit.Report, bool)
	AuditReport(id string) ([]byte, bool, error)
}

var auditReportID = regexp.MustCompile(`^[a-z]+-[0-9]{8}-[0-9]{4}$`)

// SetAudit wires the predictive audit into the API.
func (h *Handlers) SetAudit(source AuditSource) { h.audit = source }

func (h *Handlers) latestAudit(w http.ResponseWriter) (audit.Report, bool) {
	if h.audit == nil {
		writeError(w, http.StatusServiceUnavailable, "predictive audit not running: it needs the in-cluster API")
		return audit.Report{}, false
	}
	report, ok := h.audit.Latest()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "predictive audit: first pass not finished yet")
		return audit.Report{}, false
	}
	return report, true
}

func (h *Handlers) handleAuditReport(w http.ResponseWriter, _ *http.Request) {
	if report, ok := h.latestAudit(w); ok {
		writeJSON(w, http.StatusOK, report)
	}
}

func (h *Handlers) handleAuditMarkdown(w http.ResponseWriter, _ *http.Request) {
	report, ok := h.latestAudit(w)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ruptura-audit.md"`)
	_, _ = w.Write([]byte(audit.Markdown(report)))
}

func (h *Handlers) handleAuditReportByID(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if !auditReportID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid report id")
		return
	}
	if h.audit == nil {
		writeError(w, http.StatusServiceUnavailable, "predictive audit not running")
		return
	}
	data, ok, err := h.audit.AuditReport(id)
	switch {
	case err != nil:
		writeError(w, http.StatusInternalServerError, "could not read the report")
	case !ok:
		writeError(w, http.StatusNotFound, "no report with this id")
	case !json.Valid(data):
		writeError(w, http.StatusInternalServerError, "stored report is not valid JSON")
	default:
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}
}
