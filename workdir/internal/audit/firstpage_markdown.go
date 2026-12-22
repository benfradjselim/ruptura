package audit

import (
	"fmt"
	"strings"
	"time"
)

// wordSet holds the fixed words of the first page in one language.
type wordSet struct {
	title, scope, outside, state, first, evidence, impact, action, known string
	incidents, times, last, proven, unknownCause                         string
	upcoming, around, forecasts, results, notChecked                     string
	none, nothingToDo, more, moreIncidents                               string
	warnings, configuration                                              string
	colon, semicolon                                                     string
	unknown, noEvidence, over, andMore, detail                           string
	expected, unread, recent, healthy, unchecked                         string
	noForecasts, recurrences                                             string
	failing                                                              func(n int, name string) string
	toWatch                                                              func(n int) string
	states, confidence                                                   map[string]string
}

var pageWords = map[string]wordSet{
	LangEnglish: {
		title: "RELIABILITY AUDIT: %s, %s, period covered %s", scope: "Scope", outside: "Outside this scope", state: "State", first: "DO FIRST", evidence: "Evidence", impact: "Impact", action: "Action", known: " (already known)",
		incidents: "INCIDENTS OF THE PERIOD", times: "%d time%s", last: "last", proven: "proven cause", unknownCause: "unknown cause",
		upcoming: "UPCOMING RISKS", around: "around", forecasts: "FORECAST RELIABILITY", results: "%d predicted / %d late / %d missed / %d false alerts over %s", recurrences: "out of the score, %d recurrence%s nobody announced", notChecked: "NOT CHECKED",
		none: "None.", nothingToDo: "Nothing.", more: "and %d more in the detail", moreIncidents: "and %d more in the detail: %d platform, %d applications", colon: ": ", semicolon: "; ",
		unknown: "unknown", noEvidence: "none given", over: ", over %s", andMore: ", and %d more",
		warnings: "Warnings without a date: %d, see the technical detail.", configuration: "Configuration: %d point%s to review, see the technical detail.",
		detail:   "# Technical detail",
		expected: "%s is expected to fail around %s", unread: "nothing is seen failing, but this could not be read: %s", recent: "nothing is failing now, but %s failed in the last 24 hours",
		healthy: "no failure and no dated risk", unchecked: "; some checks could not be done, see the end of the page",
		noForecasts: "no score yet, measuring since %s",
		failing:     func(n int, name string) string { return fmt.Sprintf("%d failing now, starting with %s", n, name) },
		toWatch: func(n int) string {
			return fmt.Sprintf("nothing is failing, %d point%s to watch", n, plural(n))
		},
		states:     map[string]string{StateCritical: "critical", StateWatch: "to watch", StateHealthy: "healthy"},
		confidence: map[string]string{ConfidenceLow: "low confidence", ConfidenceMedium: "medium confidence", ConfidenceHigh: "high confidence", "": "unknown confidence"},
	},
	LangFrench: {
		title: "AUDIT DE FIABILITÉ : %s, %s, période couverte %s", scope: "Périmètre", outside: "Hors de ce périmètre", state: "État", first: "À FAIRE EN PREMIER", evidence: "Preuve", impact: "Impact", action: "Action", known: " (déjà connu)",
		incidents: "INCIDENTS DE LA PÉRIODE", times: "%d fois%.0s", last: "dernier", proven: "cause prouvée", unknownCause: "cause inconnue",
		upcoming: "RISQUES À VENIR", around: "vers", forecasts: "FIABILITÉ DES PRÉVISIONS", results: "%d prévues / %d en retard / %d ratées / %d fausses alertes sur %s", recurrences: "hors score, %d récidive%[2]s non annoncée%[2]s", notChecked: "NON VÉRIFIÉ",
		none: "Aucun.", nothingToDo: "Rien.", more: "et %d de plus dans le détail", moreIncidents: "et %d de plus dans le détail : %d plateforme, %d applications", colon: " : ", semicolon: " ; ",
		unknown: "inconnue", noEvidence: "non fournie", over: ", sur %s", andMore: ", et %d de plus",
		warnings: "Alertes sans date : %d, voir le détail technique.", configuration: "Configuration : %d point%s à revoir, voir le détail technique.",
		detail:   "# Détail technique, en anglais",
		expected: "panne de %s attendue vers %s", unread: "aucune panne visible, mais lecture impossible : %s", recent: "rien n'est en panne en ce moment, mais %s l'a été dans les dernières 24 heures",
		healthy: "aucune panne et aucun risque daté", unchecked: " ; certains contrôles n'ont pas pu être faits, voir en fin de page",
		noForecasts: "pas encore de score, mesure commencée le %s",
		failing: func(n int, name string) string {
			return fmt.Sprintf("%d élément%s en panne en ce moment, à commencer par %s", n, plural(n), name)
		},
		toWatch: func(n int) string {
			return fmt.Sprintf("rien n'est en panne, %d point%s à surveiller", n, plural(n))
		},
		states:     map[string]string{StateCritical: "critique", StateWatch: "à surveiller", StateHealthy: "sain"},
		confidence: map[string]string{ConfidenceLow: "confiance faible", ConfidenceMedium: "confiance moyenne", ConfidenceHigh: "confiance élevée", "": "confiance inconnue"},
	},
}

// renderFirstPage writes the page in its own language.
func renderFirstPage(p FirstPage) string {
	w := pageWords[p.Lang]
	var b strings.Builder
	fmt.Fprintf(&b, "# "+w.title+"\n\n", p.Cluster, p.GeneratedAt.UTC().Format(pageTime), periodText(p.Lang, p.Covered))
	fmt.Fprintf(&b, "%s%s%s\n\n", w.scope, w.colon, p.Scope)
	fmt.Fprintf(&b, "**%s%s%s**, %s\n\n", w.state, w.colon, w.states[p.State], p.Reason)
	renderActions(&b, w, p)
	section(&b, w, w.incidents, mapped(p.Incidents, func(i PageIncident) string {
		cause := w.unknownCause
		if i.CauseProven {
			cause = w.proven + w.colon + i.Cause
		}
		return fmt.Sprintf("%s%s%s, %s, %s %s, %s", i.Target, w.colon, i.Type, fmt.Sprintf(w.times, i.Count, plural(i.Count)), w.last, i.Last.UTC().Format(pageTime), cause)
	}), moreIncidentsText(w, p))
	section(&b, w, w.upcoming, mapped(p.Upcoming, func(k PageRisk) string {
		return fmt.Sprintf("%s%s%s, %s %s, %s", k.Target, w.colon, k.Failure, w.around, k.Date.UTC().Format(pageTime), w.confidence[k.Confidence])
	}), moreText(w, p.MoreUpcoming))
	fmt.Fprintf(&b, "## %s\n\n%s\n\n", w.forecasts, forecastText(p))
	section(&b, w, w.notChecked, mapped(p.NotChecked, func(g Gap) string { return g.What + w.colon + g.Reason }), moreText(w, p.MoreNotChecked))
	if len(p.OutsideScope) > 0 {
		fmt.Fprintf(&b, "%s%s%s\n\n", w.outside, w.colon, strings.Join(p.OutsideScope, ", "))
	}
	return b.String()
}

func renderActions(b *strings.Builder, w wordSet, p FirstPage) {
	fmt.Fprintf(b, "## %s\n\n", w.first)
	if len(p.Actions) == 0 {
		b.WriteString(w.nothingToDo + "\n")
	}
	for n, a := range p.Actions {
		known := ""
		if a.Acknowledged {
			known = w.known
		}
		fmt.Fprintf(b, "%d. **%s**%s%s%s  \n", n+1, a.Target, known, w.colon, a.Problem)
		fmt.Fprintf(b, "   %s%s%s   %s%s%s  \n", w.evidence, w.colon, a.Evidence, w.impact, w.colon, a.Impact)
		fmt.Fprintf(b, "   %s%s%s\n", w.action, w.colon, a.Action)
	}
	writeMore(b, moreText(w, p.MoreActions))
	if p.Warnings > 0 {
		writeMore(b, fmt.Sprintf(w.warnings, p.Warnings))
	}
	if p.Configuration > 0 {
		writeMore(b, fmt.Sprintf(w.configuration, p.Configuration, plural(p.Configuration)))
	}
	b.WriteString("\n")
}

func section(b *strings.Builder, w wordSet, title string, lines []string, more string) {
	fmt.Fprintf(b, "## %s\n\n", title)
	if len(lines) == 0 {
		b.WriteString(w.none + "\n\n")
		return
	}
	for _, line := range lines {
		fmt.Fprintf(b, "- %s\n", line)
	}
	writeMore(b, more)
	b.WriteString("\n")
}

func writeMore(b *strings.Builder, more string) {
	if more != "" {
		fmt.Fprintf(b, "\n%s\n", more)
	}
}

func moreText(w wordSet, more int) string {
	if more <= 0 {
		return ""
	}
	return fmt.Sprintf(w.more, more)
}

func moreIncidentsText(w wordSet, p FirstPage) string {
	if p.MoreIncidents <= 0 {
		return ""
	}
	return fmt.Sprintf(w.moreIncidents, p.MoreIncidents, p.MoreIncidentsPlatform, p.MoreIncidents-p.MoreIncidentsPlatform)
}

func forecastText(p FirstPage) string {
	w, f := pageWords[p.Lang], p.Forecasts
	recurrences := w.semicolon + fmt.Sprintf(w.recurrences, f.Recurrences, plural(f.Recurrences))
	if f.Predicted+f.Late+f.Missed+f.FalseAlerts == 0 {
		if f.Recurrences == 0 {
			recurrences = ""
		}
		since := f.Since
		if since.IsZero() {
			since = p.GeneratedAt.Add(-time.Duration(f.Period))
		}
		return fmt.Sprintf(w.noForecasts, since.UTC().Format(pageTime)) + recurrences
	}
	return fmt.Sprintf(w.results, f.Predicted, f.Late, f.Missed, f.FalseAlerts, periodText(p.Lang, f.Period)) + recurrences
}

func periodText(lang string, d Duration) string {
	if d <= 0 {
		return pageWords[lang].unknown
	}
	return translate(lang, Human(time.Duration(d)))
}
