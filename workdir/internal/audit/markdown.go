package audit

import (
	"fmt"
	"strings"
	"time"
)

// Markdown writes a report for people, in English.
func Markdown(r Report) string { return MarkdownIn(r, LangEnglish) }

// MarkdownIn writes the first page in a language, then the technical detail in
// English: the three sections, coverage, changes and outcomes.
func MarkdownIn(r Report, lang string) string {
	var b strings.Builder
	b.WriteString(renderFirstPage(Page(r, lang)))
	fmt.Fprintf(&b, "%s\n\n", pageWords[lang].detail)
	fmt.Fprintf(&b, "Report %s, generated %s, report format %s. %s.\n\n", r.Type, r.GeneratedAt.UTC().Format(time.RFC3339), r.SchemaVersion, r.Coverage.Calibration)
	fmt.Fprintf(&b, "Risks and findings: %d on the platform, %d on tenants.\n\n", total(r.CountsByScope[ScopePlatform]), total(r.CountsByScope[ScopeTenant]))

	b.WriteString("## Ongoing failures\n\n")
	writeOngoing(&b, r.Ongoing, "None detected now.\n\n")
	writeIncidents(&b, r.Incidents)
	b.WriteString("## Risks with a deadline\n\n")
	writeRisks(&b, r.Risks, r.GeneratedAt)
	b.WriteString("## Configuration findings\n\n")
	writeFindings(&b, r.Findings)
	writePlatform(&b, r.Platform)
	writeOwn(&b, r.Ruptura, r.GeneratedAt)

	b.WriteString("## Coverage\n\n")
	fmt.Fprintf(&b, "Platform %s %s, %d nodes. Prometheus: %s, retention %s.\n\n", r.Coverage.Platform, r.Coverage.Version, r.Coverage.Nodes, orNone(r.Coverage.Prometheus), orNone(r.Coverage.Retention))
	if len(r.Coverage.Seen) > 0 {
		fmt.Fprintf(&b, "Seen: %s.\n\n", strings.Join(r.Coverage.Seen, ", "))
	}
	for _, g := range r.Coverage.NotSeen {
		fmt.Fprintf(&b, "- Not seen: %s (%s)\n", g.What, g.Reason)
	}
	if len(r.Coverage.NotSeen) > 0 {
		b.WriteString("\n")
	}

	b.WriteString("## Changes\n\n")
	fmt.Fprintf(&b, "New %d, resolved %d, still open %d, deadline now estimated %d.\n\n", len(r.Changes.New), len(r.Changes.Resolved), len(r.Changes.StillOpen), len(r.Changes.Calibrated))
	b.WriteString("## Outcomes\n\n")
	fmt.Fprintf(&b, "Predicted %d, late %d, missed %d, announced but not happened %d.\n", r.Outcomes.Predicted, r.Outcomes.Late, r.Outcomes.Missed, r.Outcomes.NotHappened)
	fmt.Fprintf(&b, "Not scored: %d failures already ongoing, with %d more occurrences nobody announced.\n", r.Outcomes.AlreadyOngoing, r.Outcomes.Recurrences)
	return b.String()
}

func writeOngoing(b *strings.Builder, ongoing []Ongoing, none string) {
	if len(ongoing) == 0 {
		b.WriteString(none)
		return
	}
	for _, o := range ongoing {
		forgotten := ""
		if o.Forgotten {
			forgotten = " (left alone for a while)"
		}
		fmt.Fprintf(b, "- **%s** `%s` %s%s. %s Action: %s\n", o.Level, o.Target, o.Card, forgotten, strings.Join(o.Evidence, "; "), o.Action)
		writeAcknowledged(b, o.Acknowledgement)
		writeAdvice(b, o.Advice)
		writeImpact(b, o.Impact)
	}
	b.WriteString("\n")
}

func writeIncidents(b *strings.Builder, in Incidents) {
	b.WriteString("## Incidents of the period\n\n")
	if in.From == nil {
		b.WriteString("No history: only the last termination of each container is known.\n\n")
	} else {
		fmt.Fprintf(b, "Period covered: %s, from %s to %s.\n\n", Human(time.Duration(in.Covered)), in.From.UTC().Format(time.RFC3339), in.To.UTC().Format(time.RFC3339))
	}
	writeIncidentItems(b, in.Items, "None seen.\n\n")
}

func writeIncidentItems(b *strings.Builder, items []Incident, none string) {
	if len(items) == 0 {
		b.WriteString(none)
		return
	}
	for _, i := range items {
		cause := "cause unknown"
		if i.CauseProven {
			cause = "cause proven: " + i.Cause
		}
		if i.Confirmed < i.Count {
			cause += fmt.Sprintf(" (reason read for %d of %d)", i.Confirmed, i.Count)
		}
		times := timesText(i.Count)
		if i.Earlier > 0 {
			times += fmt.Sprintf(" (%d before this period)", i.Earlier)
		}
		first := ""
		if i.Count == 1 || i.First.Before(i.Last) {
			first = "first " + i.First.UTC().Format(time.RFC3339) + ", "
		}
		fmt.Fprintf(b, "- `%s` %s, %s, %slast %s, %s\n", i.Workload, i.Type, times, first, i.Last.UTC().Format(time.RFC3339), cause)
	}
	b.WriteString("\n")
}

func timesText(n int) string {
	if n == 1 {
		return "once"
	}
	return fmt.Sprintf("%d times", n)
}

func writeRisks(b *strings.Builder, risks []Risk, now time.Time) {
	if len(risks) == 0 {
		b.WriteString("None found.\n\n")
		return
	}
	b.WriteString("| Id | Level | Target | Deadline | Confidence | Summary | Action |\n|---|---|---|---|---|---|---|\n")
	for _, k := range risks {
		fmt.Fprintf(b, "| %s | %s | `%s` | %s | %s | %s | %s |\n", k.ID, k.Level, k.Target, deadlineText(k, now), orNone(k.Confidence), k.Summary, k.Action)
	}
	b.WriteString("\n")
	for _, k := range risks {
		fmt.Fprintf(b, "- `%s`\n", k.Target)
		writeAcknowledged(b, k.Acknowledgement)
		writeAdvice(b, k.Advice)
		writeImpact(b, k.Impact)
	}
	b.WriteString("\n")
}

func writeAcknowledged(b *strings.Builder, a Acknowledgement) {
	if !a.Acknowledged {
		return
	}
	note := a.AcknowledgedNote
	if note == "" {
		note = "no note"
	}
	fmt.Fprintf(b, "  Acknowledged: %s\n", note)
}

func writeAdvice(b *strings.Builder, a *Advice) {
	if a == nil {
		return
	}
	fmt.Fprintf(b, "  Probable cause: %s. Expected effect: %s.\n  Look first: `%s`\n", a.Cause, a.Effect, a.Command)
}

func writeImpact(b *strings.Builder, impact []string) {
	fmt.Fprintf(b, "  Impact: %s\n", impactText(impact))
}

func writeFindings(b *strings.Builder, findings []Risk) {
	if len(findings) == 0 {
		b.WriteString("None found.\n\n")
		return
	}
	for _, f := range findings {
		fmt.Fprintf(b, "- **%s** %s `%s`: %s. Action: %s\n", f.ID, f.Level, f.Target, f.Summary, f.Action)
		writeAcknowledged(b, f.Acknowledgement)
		writeAdvice(b, f.Advice)
		writeImpact(b, f.Impact)
		if len(f.Exposed) > 0 {
			fmt.Fprintf(b, "  Evicted first: %s\n", strings.Join(f.Exposed, ", "))
		}
	}
	b.WriteString("\n")
}

func total(counts map[string]int) int {
	sum := 0
	for _, n := range counts {
		sum += n
	}
	return sum
}

// writePlatform counts the platform posture; the JSON report lists it.
func writePlatform(b *strings.Builder, p Posture) {
	if len(p.Items) == 0 {
		return
	}
	fmt.Fprintf(b, "## Platform\n\n%d workloads without a memory limit and %d namespaces without a LimitRange belong to the platform. No action is advised; the JSON report lists them.\n\n", p.Counts["W1"], p.Counts["NS2"])
}

func writeOwn(b *strings.Builder, o Own, now time.Time) {
	if len(o.Ongoing)+len(o.Incidents)+len(o.Risks)+len(o.Findings) == 0 {
		return
	}
	b.WriteString("## Ruptura itself\n\n")
	writeOngoing(b, o.Ongoing, "")
	writeIncidentItems(b, o.Incidents, "")
	if len(o.Risks) > 0 {
		writeRisks(b, o.Risks, now)
	}
	if len(o.Findings) > 0 {
		writeFindings(b, o.Findings)
	}
}

func deadlineText(k Risk, now time.Time) string {
	if k.Calibration == Calibrating && k.ReadyAt != nil {
		return "calibrating, deadline available in about " + Human(k.ReadyAt.Sub(now))
	}
	if k.Deadline == nil {
		return "none"
	}
	return fmt.Sprintf("%s (in %s)", k.Deadline.UTC().Format("2006-01-02 15:04 MST"), Human(k.Deadline.Sub(now)))
}
