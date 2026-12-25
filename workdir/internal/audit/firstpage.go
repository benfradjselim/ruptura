package audit

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// States of the cluster on the first page.
const (
	StateCritical = "critical"
	StateWatch    = "watch"
	StateHealthy  = "healthy"
)

const (
	// maxPageItems bounds every list of the first page, which fits one page.
	maxPageItems = 5
	// maxReasonLength bounds the text of an API error on the first page.
	maxReasonLength = 160
	// urgentWithin is how close a deadline makes the cluster critical, and how
	// recent an incident keeps it under watch.
	urgentWithin = 24 * time.Hour

	pageTime = "2006-01-02 15:04 UTC"
)

// FirstPage answers, in plain words: what to do first, what happened, what is
// coming, how good the forecasts are and what was not checked.
type FirstPage struct {
	Lang    string `json:"lang"`
	Cluster string `json:"cluster"`
	// Scope is what the page covers, OutsideScope what it leaves out.
	Scope        string    `json:"scope"`
	OutsideScope []string  `json:"outsideScope,omitempty"`
	GeneratedAt  time.Time `json:"generatedAt"`
	// Covered is the period the report looks at, zero when unknown.
	Covered     Duration     `json:"covered"`
	State       string       `json:"state"`
	Reason      string       `json:"reason"`
	Actions     []PageAction `json:"actions"`
	MoreActions int          `json:"moreActions"`
	// Warnings counts what has neither failed nor a date, and Configuration
	// the findings. The detail of the report lists both.
	Warnings      int            `json:"warnings"`
	Configuration int            `json:"configuration"`
	Incidents     []PageIncident `json:"incidents"`
	MoreIncidents int            `json:"moreIncidents"`
	// MoreIncidentsPlatform is how many of MoreIncidents are on the platform;
	// the others are on applications.
	MoreIncidentsPlatform int        `json:"moreIncidentsPlatform"`
	Upcoming              []PageRisk `json:"upcoming"`
	MoreUpcoming          int        `json:"moreUpcoming"`
	Forecasts             Forecasts  `json:"forecasts"`
	NotChecked            []Gap      `json:"notChecked"`
	MoreNotChecked        int        `json:"moreNotChecked"`
}

// PageAction is one thing to do.
type PageAction struct {
	Target       string `json:"target"`
	Problem      string `json:"problem"`
	Evidence     string `json:"evidence"`
	Impact       string `json:"impact"`
	ImpactProven bool   `json:"impactProven"`
	Action       string `json:"action"`
	// Command is read-only: it shows the cause before anything is changed.
	Command      string `json:"command,omitempty"`
	Acknowledged bool   `json:"acknowledged,omitempty"`
}

// PageIncident is one incident of the period.
type PageIncident struct {
	Target      string    `json:"target"`
	Type        string    `json:"type"`
	Count       int       `json:"count"`
	Last        time.Time `json:"last"`
	Cause       string    `json:"cause,omitempty"`
	CauseProven bool      `json:"causeProven"`
}

// PageRisk is one failure expected at a date.
type PageRisk struct {
	Target     string    `json:"target"`
	Failure    string    `json:"failure"`
	Date       time.Time `json:"date"`
	Confidence string    `json:"confidence"`
}

// Forecasts counts the results of the forecasts over Period.
type Forecasts struct {
	// Since is when the scoring started, zero in a report before 8.10.2.
	Since       time.Time `json:"since"`
	Period      Duration  `json:"period"`
	Predicted   int       `json:"predicted"`
	Late        int       `json:"late"`
	Missed      int       `json:"missed"`
	FalseAlerts int       `json:"falseAlerts"`
	// Recurrences are new occurrences of a failure already open that nobody
	// announced. They are out of the score.
	Recurrences int `json:"recurrences"`
}

// ValidLang reports whether the first page exists in the language.
func ValidLang(lang string) bool { return lang == LangEnglish || lang == LangFrench }

// Page builds the first page of a report in a language. The forecast results
// come from the page Build made, which read the ledger.
func Page(r Report, lang string) FirstPage {
	candidates, warnings := pageCandidates(r)
	incidents := pageIncidents(r)
	upcoming := datedRisks(r)
	gaps := pageGaps(r)
	page := FirstPage{
		Lang: lang, Cluster: clusterName(r.Coverage), Scope: r.Coverage.scopeText(), GeneratedAt: r.GeneratedAt, Covered: coveredPeriod(r), Forecasts: r.FirstPage.Forecasts,
		MoreActions: beyondPage(len(candidates)), Warnings: warnings, Configuration: len(r.Findings) + len(r.Ruptura.Findings), MoreIncidents: beyondPage(len(incidents)),
		MoreUpcoming: beyondPage(len(upcoming)), MoreNotChecked: beyondPage(len(gaps)),
	}
	platform, _ := partition(incidents[len(incidents)-page.MoreIncidents:], func(i Incident) bool { return scopeOf(i.Level, i.Workload) == ScopePlatform })
	page.MoreIncidentsPlatform = len(platform)
	page.State, page.Reason = pageState(lang, r, candidates, warnings, incidents, upcoming)
	page.Actions = mapped(firstOf(candidates), func(c candidate) PageAction { return c.action(lang) })
	page.Incidents = mapped(firstOf(incidents), func(i Incident) PageIncident {
		return PageIncident{Target: plainTarget(lang, i.Level, i.Workload, i.Workload), Type: translate(lang, i.Type), Count: i.Count, Last: i.Last,
			Cause: translate(lang, i.Cause), CauseProven: i.CauseProven}
	})
	page.Upcoming = mapped(firstOf(upcoming), func(k Risk) PageRisk {
		return PageRisk{Target: plainTarget(lang, k.Level, k.Target, k.Workload), Failure: problemText(lang, k.Card), Date: *k.Deadline, Confidence: k.Confidence}
	})
	page.NotChecked = mapped(firstOf(gaps), func(g pageGap) Gap {
		return Gap{What: strings.Join(mapped(g.what, func(w string) string { return translate(lang, w) }), ", "), Reason: shorten(translate(lang, g.reason))}
	})
	page.OutsideScope = mapped(r.Coverage.OutsideScope, func(what string) string { return translate(lang, what) })
	return page
}

func firstOf[T any](items []T) []T { return items[:min(len(items), maxPageItems)] }

func beyondPage(n int) int { return max(0, n-maxPageItems) }

// coveredPeriod is the time the incident history covers, else the samples.
func coveredPeriod(r Report) Duration {
	if r.Incidents.From != nil {
		return r.Incidents.Covered
	}
	return r.HistoryDepth
}

func clusterName(c Coverage) string {
	if c.Cluster != "" {
		return c.Cluster
	}
	platform := "Kubernetes"
	if c.Platform == "openshift" {
		platform = "OpenShift"
	}
	return strings.TrimSpace(platform + " " + c.Version)
}

// plainTarget names what is concerned without the notation of the rules.
func plainTarget(lang, level, target, workload string) string {
	node, namespace := "server ", "namespace "
	if lang == LangFrench {
		node = "serveur "
	}
	if busiest, ok := strings.CutPrefix(target, "busiest node "); ok {
		return node + busiest
	}
	switch level {
	case LevelNode:
		if name, mount, ok := strings.Cut(target, ":"); ok {
			return fmt.Sprintf("%s%s (%s)", node, name, mount)
		}
		return node + target
	case LevelNamespace:
		if name, quota, ok := strings.Cut(target, "/"); ok {
			return fmt.Sprintf("%s%s (%s)", namespace, name, quota)
		}
		return namespace + target
	}
	return subject(workload, target)
}

// datedRisks are the risks with a deadline of every block, the nearest first.
func datedRisks(r Report) []Risk {
	var out []Risk
	for _, k := range slices.Concat(r.Risks, r.Ruptura.Risks) {
		if k.Calibration == Ready && k.Deadline != nil {
			out = append(out, k)
		}
	}
	slices.SortStableFunc(out, func(a, b Risk) int {
		return cmp.Or(a.Deadline.Compare(*b.Deadline), cmp.Compare(a.Target, b.Target))
	})
	return out
}

// endedWithoutError is an incident type that is not a failure.
const endedWithoutError = "container ended without error"

// incidentRank is the gravity of an incident: a node down, a workload still
// down, a failure that ended, then what is not a failure.
func incidentRank(i Incident) int {
	switch {
	case i.Type == endedWithoutError:
		return 3
	case i.Type == IncidentNodeDown:
		return 0
	case i.StillFailing:
		return 1
	}
	return 2
}

// pageIncidents lists the incidents of every block, the gravest first, then
// the most frequent.
func pageIncidents(r Report) []Incident {
	out := slices.Concat(r.Incidents.Items, r.Ruptura.Incidents)
	slices.SortStableFunc(out, func(a, b Incident) int {
		return cmp.Or(cmp.Compare(incidentRank(a), incidentRank(b)), cmp.Compare(b.Count, a.Count), b.Last.Compare(a.Last), cmp.Compare(a.Workload, b.Workload))
	})
	return out
}

// pageGap is one reason that kept several things from being checked.
type pageGap struct {
	what   []string
	reason string
}

// pageGaps groups by reason what was not checked, then adds the risks that
// have no date yet.
func pageGaps(r Report) []pageGap {
	var out []pageGap
	for _, g := range r.Coverage.NotSeen {
		i := slices.IndexFunc(out, func(known pageGap) bool { return known.reason == g.Reason })
		if i < 0 {
			out = append(out, pageGap{what: []string{g.What}, reason: g.Reason})
			continue
		}
		out[i] = pageGap{what: append(slices.Clone(out[i].what), g.What), reason: g.Reason}
	}
	return append(out, undatedGaps(slices.Concat(r.Risks, r.Ruptura.Risks))...)
}

func undatedGaps(risks []Risk) []pageGap {
	young, unsteady := 0, 0
	var first time.Time
	for _, k := range risks {
		switch {
		case k.Calibration != Calibrating:
		case receded(k):
			unsteady++
		default:
			young++
			if k.ReadyAt != nil && (first.IsZero() || k.ReadyAt.Before(first)) {
				first = *k.ReadyAt
			}
		}
	}
	const what = "dates of some risks"
	var out []pageGap
	if young > 0 {
		reason := fmt.Sprintf("%d risk%s without enough history yet", young, plural(young))
		if !first.IsZero() {
			reason += "; first date expected around " + first.UTC().Format(pageTime)
		}
		out = append(out, pageGap{what: []string{what}, reason: reason})
	}
	if unsteady > 0 {
		out = append(out, pageGap{what: []string{what}, reason: fmt.Sprintf("%d risk%s without a steady trend", unsteady, plural(unsteady))})
	}
	return out
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// shorten keeps a reason on one line.
func shorten(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) <= maxReasonLength {
		return string(runes)
	}
	return string(runes[:maxReasonLength]) + "…"
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}
