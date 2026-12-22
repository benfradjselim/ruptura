package api

import (
	"cmp"
	"encoding/json"
	"net/http"
	"regexp"

	"github.com/gorilla/mux"

	"github.com/benfradjselim/ruptura/internal/audit"
)

// AuditSource gives the latest reliability audit pass and stored reports.
type AuditSource interface {
	Latest() (audit.Report, bool)
	AuditReport(id string) ([]byte, bool, error)
}

var auditReportID = regexp.MustCompile(`^[a-z]+-[0-9]{8}-[0-9]{4}$`)

// SetAudit wires the reliability audit into the API.
func (h *Handlers) SetAudit(source AuditSource) { h.audit = source }

// noAudit answers why the scope of the instance has no report. That is a
// choice, not an error.
type noAudit struct {
	Scope   string `json:"scope"`
	Message string `json:"message"`
}

// noReport is the reason there is no report, empty when there is one.
func (h *Handlers) noReport() string {
	if h.audit == nil {
		return ""
	}
	return audit.NoReport(h.levelScope)
}

func (h *Handlers) latestAudit(w http.ResponseWriter) (audit.Report, bool) {
	if h.audit == nil {
		writeError(w, http.StatusServiceUnavailable, "reliability audit not running: it needs the in-cluster API")
		return audit.Report{}, false
	}
	report, ok := h.audit.Latest()
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "reliability audit: first pass not finished yet")
		return audit.Report{}, false
	}
	return report, true
}

// auditLang reads the language asked for, empty when the request asks for none.
func auditLang(w http.ResponseWriter, r *http.Request) (string, bool) {
	lang := r.URL.Query().Get("lang")
	if lang != "" && !audit.ValidLang(lang) {
		writeError(w, http.StatusBadRequest, "invalid lang: use en or fr")
		return "", false
	}
	return lang, true
}

// pageLang is the language asked for, else the one of the report, else English.
func pageLang(asked string, report audit.Report) string {
	return cmp.Or(asked, report.FirstPage.Lang, audit.LangEnglish)
}

func (h *Handlers) handleAuditReport(w http.ResponseWriter, r *http.Request) {
	lang, ok := auditLang(w, r)
	if !ok {
		return
	}
	if message := h.noReport(); message != "" {
		writeJSON(w, http.StatusOK, noAudit{Scope: h.levelScope, Message: message})
		return
	}
	report, ok := h.latestAudit(w)
	if !ok {
		return
	}
	report.FirstPage = audit.Page(report, pageLang(lang, report))
	writeJSON(w, http.StatusOK, report)
}

func (h *Handlers) handleAuditMarkdown(w http.ResponseWriter, r *http.Request) {
	lang, ok := auditLang(w, r)
	if !ok {
		return
	}
	if message := h.noReport(); message != "" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		_, _ = w.Write([]byte(message + "\n"))
		return
	}
	report, ok := h.latestAudit(w)
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="ruptura-audit.md"`)
	_, _ = w.Write([]byte(audit.MarkdownIn(report, pageLang(lang, report))))
}

func (h *Handlers) handleAuditReportByID(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if !auditReportID.MatchString(id) {
		writeError(w, http.StatusBadRequest, "invalid report id")
		return
	}
	if h.audit == nil {
		writeError(w, http.StatusServiceUnavailable, "reliability audit not running")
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
