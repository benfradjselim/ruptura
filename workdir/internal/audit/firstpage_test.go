package audit

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

func seenCoverage(gaps ...Gap) Coverage {
	return Coverage{Platform: "openshift", Version: "v1.31.0", Cluster: "lab.example.com", Nodes: 3, Seen: []string{"pods"}, NotSeen: gaps}
}

func dayOfIncidents(items ...Incident) Incidents {
	return Incidents{From: at(-24 * time.Hour), To: now, Covered: Duration(24 * time.Hour), Items: items}
}

// brokenInput is a cluster with a failure, a dated risk and a finding.
func brokenInput() Input {
	return Input{ID: "pass-1", Type: TypeAuditPass, Now: now, Coverage: seenCoverage(),
		Ongoing: []Ongoing{{Card: "oom_killed", Kind: "detected", Level: LevelWorkload, Target: "shop/db", Workload: "shop/db",
			Action: "Find what uses the memory before changing the limit; if you raise it, do it in steps and watch the next peak", Evidence: []string{"3 OOM kills, about every 40 min", "Kubernetes reports OOMKilled"}}},
		Risks: []Risk{{ID: "LIVE", Card: "saturation", Level: LevelWorkload, Target: "shop/api", Workload: "shop/api", Severity: SeverityCritical,
			Calibration: Ready, Confidence: ConfidenceHigh, Deadline: at(3 * time.Hour), Evidence: []Evidence{{Value: "Memory at 81% of its limit"}},
			History: Duration(5 * time.Hour), Action: "Find the leak first (heap profile, recent release); a higher limit only buys time"}},
		Findings: []Risk{{ID: "C1", Card: CardPDBBlocksDrain, Level: LevelCluster, Target: "shop/cart", Severity: SeverityWarning,
			Evidence: []Evidence{{Value: "minAvailable 1, maxUnavailable none, 1 of 1 healthy, disruptionsAllowed 0"}}, Action: "Allow at least one disruption (maxUnavailable 1) or add a replica"}},
		Incidents: dayOfIncidents(Incident{Workload: "shop/db", Level: LevelWorkload, Type: "out of memory kill", Count: 3, Confirmed: 3,
			First: *at(-2 * time.Hour), Last: *at(-10 * time.Minute), Cause: "the kernel killed the process because it had no memory left (reason OOMKilled)", CauseProven: true}),
	}
}

func pageOf(in Input) FirstPage {
	r, _ := Build(in, NewLedger())
	return r.FirstPage
}

func TestFirstPage_HealthyClusterSaysSo(t *testing.T) {
	p := pageOf(Input{Now: now, Coverage: seenCoverage(), Incidents: dayOfIncidents(),
		Findings: []Risk{{ID: "NS2", Card: CardNoLimitRange, Level: LevelNamespace, Target: "shop", Severity: SeverityInfo}}})

	if p.State != StateHealthy || len(p.Actions)+len(p.Incidents)+len(p.Upcoming)+len(p.NotChecked) != 0 {
		t.Fatalf("page = %+v", p)
	}
	if !strings.Contains(p.Reason, "no failure") {
		t.Fatalf("reason = %q", p.Reason)
	}
}

func TestFirstPage_FailingCluster(t *testing.T) {
	p := pageOf(brokenInput())

	if p.State != StateCritical || !strings.Contains(p.Reason, "shop/db") {
		t.Fatalf("state = %s, %q", p.State, p.Reason)
	}
	var targets []string
	for _, a := range p.Actions {
		targets = append(targets, a.Target)
	}
	if got := strings.Join(targets, ","); got != "shop/db,shop/api" {
		t.Fatalf("actions = %s", got)
	}
	if got := p.Actions[1].Evidence; got != "Memory at 81% of its limit, over 5 hours" {
		t.Fatalf("evidence = %q", got)
	}
	if len(p.Upcoming) != 1 || p.Upcoming[0].Target != "shop/api" || !p.Upcoming[0].Date.Equal(*at(3 * time.Hour)) {
		t.Fatalf("upcoming = %+v", p.Upcoming)
	}
	if len(p.Incidents) != 1 || p.Incidents[0].Count != 3 || !p.Incidents[0].CauseProven {
		t.Fatalf("incidents = %+v", p.Incidents)
	}
}

func TestFirstPage_TooLittleHistory(t *testing.T) {
	p := pageOf(Input{Now: now, Coverage: seenCoverage(), Risks: []Risk{
		{ID: "W3", Card: CardMemoryToLimit, Level: LevelWorkload, Target: "a/p/c", Severity: SeverityInfo, Calibration: Calibrating, ReadyAt: at(9 * time.Hour)},
		{ID: "W3", Card: CardMemoryToLimit, Level: LevelWorkload, Target: "a/q/c", Severity: SeverityInfo, Calibration: Calibrating, ReadyAt: at(5 * time.Hour)},
	}})

	if len(p.Actions)+len(p.Upcoming) != 0 {
		t.Fatalf("a risk without a date was announced: %+v", p)
	}
	if len(p.NotChecked) != 1 || p.NotChecked[0].Reason != "2 risks without enough history yet; first date expected around 2026-12-16 17:00 UTC" {
		t.Fatalf("not checked = %+v", p.NotChecked)
	}
	if md := renderFirstPage(p); !strings.Contains(md, "period covered unknown") {
		t.Fatalf("period invented:\n%s", md)
	}
}

func TestFirstPage_MissingRightsIsNotHealthy(t *testing.T) {
	const reason = "not readable: missing get/list in the reader ClusterRole"
	p := pageOf(Input{Now: now, Incidents: dayOfIncidents(), Coverage: seenCoverage(Gap{What: "pods", Reason: reason}, Gap{What: "nodes", Reason: reason})})

	if p.State != StateWatch || !strings.Contains(p.Reason, "pods") {
		t.Fatalf("state = %s, %q", p.State, p.Reason)
	}
	if len(p.NotChecked) != 1 || p.NotChecked[0].What != "pods, nodes" || p.NotChecked[0].Reason != reason {
		t.Fatalf("not checked = %+v", p.NotChecked)
	}
}

func TestFirstPage_Order(t *testing.T) {
	dated := func(name string, d time.Duration, proven bool) Risk {
		return Risk{ID: "W3", Card: CardMemoryToLimit, Level: LevelWorkload, Target: name, Workload: name, Severity: SeverityCritical, Calibration: Ready, Deadline: at(d), ImpactProven: proven, Impact: []string{"Service x points to it"}}
	}
	known := dated("a/known", time.Hour, true)
	known.Acknowledged = true
	r := Report{GeneratedAt: now, Risks: []Risk{known, dated("a/late", 9*time.Hour, false), dated("a/soon", 2*time.Hour, false), dated("a/called", 20*time.Hour, true)},
		Findings: []Risk{
			{ID: "W1", Card: CardNoMemoryLimit, Target: "a/late", Workload: "a/late", Level: LevelWorkload, Severity: SeverityWarning},
			{ID: "W1", Card: CardNoMemoryLimit, Target: "a/exposed", Workload: "a/exposed", Level: LevelWorkload, Severity: SeverityWarning, ImpactProven: true},
			{ID: "W1", Card: CardNoMemoryLimit, Target: "a/zzz", Workload: "a/zzz", Level: LevelWorkload, Severity: SeverityWarning},
		}}

	p := Page(r, LangEnglish)

	var got []string
	for _, a := range p.Actions {
		got = append(got, a.Target)
	}
	if strings.Join(got, ",") != "a/called,a/soon,a/late,a/known" || p.MoreActions != 0 {
		t.Fatalf("order = %v, more = %d", got, p.MoreActions)
	}
}

func TestFirstPage_HidesInternalNames(t *testing.T) {
	in := brokenInput()
	in.Findings = append(in.Findings,
		Risk{ID: "C2", Card: CardNMinusOne, Level: LevelCluster, Target: "busiest node n1", Severity: SeverityWarning, Summary: "if n1 goes down, 8.0 GiB of memory requests must move but only 2.0 GiB is free on the other nodes", Evidence: []Evidence{{Value: "3 schedulable nodes"}}})
	r, _ := Build(in, NewLedger())
	internal := regexp.MustCompile(`\b(W[1-4]|N[12]|NS[12]|C[12]|LIVE)\b|oom_killed|pdb-blocks|busiest`)

	for _, lang := range []string{LangEnglish, LangFrench} {
		md := renderFirstPage(Page(r, lang))
		if found := internal.FindString(md); found != "" {
			t.Errorf("%s page shows %q:\n%s", lang, found, md)
		}
		if n := strings.Count(md, "\n"); n > 60 {
			t.Errorf("%s page has %d lines", lang, n)
		}
	}
}

func TestFirstPage_FrenchTemplate(t *testing.T) {
	r, _ := Build(brokenInput(), NewLedger())

	got := renderFirstPage(Page(r, LangFrench))

	for _, want := range []string{
		"# AUDIT DE FIABILITÉ : lab.example.com, 2026-12-16 12:00 UTC, période couverte 24 heures\n",
		"**État : critique**, 1 élément en panne en ce moment, à commencer par shop/db\n",
		"## À FAIRE EN PREMIER\n",
		"1. **shop/db** : elle a été arrêtée par manque de mémoire  \n   Preuve : 3 arrêts par manque de mémoire, environ toutes les 40 min ; Kubernetes signale OOMKilled   Impact : non établi  \n   Action : Trouver ce qui consomme",
		"## INCIDENTS DE LA PÉRIODE\n",
		"- shop/db : arrêt par manque de mémoire, 3 fois, dernier 2026-12-16 11:50 UTC, cause prouvée : le système",
		"## RISQUES À VENIR\n",
		"- shop/api : sa mémoire monte sans redescendre : elle sera arrêtée en atteignant sa limite, vers 2026-12-16 15:00 UTC, confiance élevée\n",
		"## FIABILITÉ DES PRÉVISIONS\n",
		"## NON VÉRIFIÉ\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

// An outage goes first, even against a degraded workload somebody calls.
func TestFirstPage_OutageBeforeDegraded(t *testing.T) {
	failing := func(card, name string, proven bool) Ongoing {
		return Ongoing{Card: card, Kind: "detected", Level: LevelWorkload, Target: name, Workload: name, ImpactProven: proven, Impact: []string{"shop/front calls it"}}
	}
	for _, tc := range []struct {
		name    string
		ongoing []Ongoing
		risks   []Risk
		want    string
	}{
		{"cpu throttling", []Ongoing{failing("cpu_throttling", "demo-shop/cpu-batch", false), failing("crash_loop", "demo-shop/crash-pay", false)}, nil, "demo-shop/crash-pay,demo-shop/cpu-batch"},
		{"proven impact", []Ongoing{failing("error_budget_burn", "trace-demo/payments", true), failing("crash_loop", "demo-shop/crash-pay", false)}, nil, "demo-shop/crash-pay,trace-demo/payments"},
		{"dated risk", []Ongoing{failing("crash_loop", "demo-shop/crash-pay", false)}, []Risk{{ID: "LIVE", Card: "saturation", Level: LevelWorkload, Target: "a/leak", Workload: "a/leak",
			Severity: SeverityCritical, Calibration: Ready, Deadline: at(time.Hour), ImpactProven: true, Impact: []string{"shop/front calls it"}}}, "demo-shop/crash-pay,a/leak"},
		{"same workload", []Ongoing{failing("cpu_throttling", "a/both", true), failing("crash_loop", "a/both", false)}, nil, "a/both"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Page(Report{GeneratedAt: now, Ongoing: tc.ongoing, Risks: tc.risks}, LangEnglish)

			got := mapped(p.Actions, func(a PageAction) string { return a.Target })
			if strings.Join(got, ",") != tc.want {
				t.Fatalf("order = %v, want %s", got, tc.want)
			}
		})
	}
}

func TestFirstPage_ScoresForecastsOverPasses(t *testing.T) {
	forecast := Risk{ID: "LIVE", Card: "saturation", Level: LevelWorkload, Target: "a/leak", Workload: "a/leak", Calibration: Ready, Deadline: at(time.Hour)}
	_, ledger := Build(Input{Now: now, Risks: []Risk{forecast}}, NewLedger())
	later := now.Add(time.Hour)
	_, ledger = Build(Input{Now: later, OOMKills: map[string]time.Time{"a/leak": later, "a/spike": later}}, ledger)
	stored, err := json.Marshal(pruneLedger(ledger, later))
	if err != nil {
		t.Fatal(err)
	}
	ledger, ok := decodeLedger(stored)
	if !ok {
		t.Fatal("ledger not read back")
	}

	r, ledger := Build(Input{Now: now.Add(3 * time.Hour)}, ledger)

	if f := r.FirstPage.Forecasts; f.Predicted != 1 || f.Missed != 1 || f.FalseAlerts != 0 || time.Duration(f.Period) != 3*time.Hour {
		t.Fatalf("forecasts = %+v", f)
	}
	old, _ := Build(Input{Now: now.Add(40 * 24 * time.Hour)}, ledger)
	if f := old.FirstPage.Forecasts; f.Predicted != 0 || time.Duration(f.Period) != ledgerKeep {
		t.Fatalf("old results still counted: %+v", f)
	}
}

// Before any result the page gives the start of the measure, never 0 / 0 / 0.
func TestFirstPage_NoScoreBeforeAResult(t *testing.T) {
	_, ledger := Build(Input{Now: now}, NewLedger())
	later := now.Add(40 * 24 * time.Hour)
	quiet, ledger := Build(Input{Now: later}, ledger)
	missed, _ := Build(Input{Now: later.Add(time.Hour), OOMKills: map[string]time.Time{"a/spike": later.Add(time.Hour)}}, ledger)

	for _, tc := range []struct {
		name, lang, want string
		report           Report
	}{
		{"no result", LangEnglish, "no score yet, measuring since 2026-12-16 12:00 UTC\n", quiet},
		{"no result in French", LangFrench, "pas encore de score, mesure commencée le 2026-12-16 12:00 UTC\n", quiet},
		{"a missed failure", LangEnglish, "0 predicted / 0 late / 1 missed / 0 false alerts over 30 days; out of the score, 0 recurrences nobody announced\n", missed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			md := renderFirstPage(Page(tc.report, tc.lang))

			if !strings.Contains(md, tc.want) || strings.Contains(md, "0 predicted / 0 late / 0 missed / 0 false") {
				t.Fatalf("missing %q in:\n%s", tc.want, md)
			}
		})
	}
}

func TestMarkdown_StartsWithTheFirstPage(t *testing.T) {
	r, _ := Build(brokenInput(), NewLedger())

	english, french := Markdown(r), MarkdownIn(r, LangFrench)

	if !strings.HasPrefix(english, "# RELIABILITY AUDIT: lab.example.com") || !strings.HasPrefix(french, "# AUDIT DE FIABILITÉ : lab.example.com") {
		t.Fatalf("english:\n%.200s\nfrench:\n%.200s", english, french)
	}
	if !strings.Contains(french, "Détail technique, en anglais") || !strings.Contains(french, "## Ongoing failures") {
		t.Fatal("the French report lost its detail")
	}
}

func TestPhrases_CoverTheCatalog(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range catalog.Cards {
		var modes []string
		if c.FailureMode != "" {
			modes = append(modes, c.FailureMode)
		}
		for _, m := range c.Modes {
			modes = append(modes, m)
		}
		for _, m := range modes {
			if phrases.Problems[problemKey(m)][LangFrench] == "" || phrases.Problems[problemKey(m)][LangEnglish] == "" {
				t.Errorf("card %s: no plain words for %q", c.ID, m)
			}
		}
		for _, text := range []string{c.Action, c.Evidence} {
			if text != "" && translate(LangFrench, text) == text {
				t.Errorf("card %s: not translated: %q", c.ID, text)
			}
		}
	}
}

func TestTranslate(t *testing.T) {
	tests := []struct{ in, want string }{
		{"rising, now at 81 % of the limit, 5 hours of history", "en hausse, à 81 % de la limite, 5 heures d'historique"},
		{"shop/web calls it (12.5 calls/min observed)", "shop/web l'appelle (12.5 appels/min observés)"},
		{"something nobody translated", "something nobody translated"},
		{"OOMKilled again 7 minutes ago, 301 stops of the workload in 2 days", "nouvel arrêt par manque de mémoire (OOMKilled) il y a 7 minutes, 301 arrêts de la charge en 2 jours"},
		{"CrashLoopBackOff, 3818 stops of the workload in 6 days, last reason Error", "redémarre en boucle, 3818 arrêts de la charge en 6 jours, dernière raison Error"},
		{"CrashLoopBackOff after OOMKilled, 12 restarts", "redémarre en boucle après manque de mémoire (OOMKilled), 12 redémarrages"},
		{"Set a memory limit of at least api: 256Mi; the change restarts the pods", "Fixer une limite de mémoire d'au moins api: 256Mi ; ce changement redémarre les pods"},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			if got := translate(LangFrench, tt.in); got != tt.want {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
			if got := translate(LangEnglish, tt.in); got != tt.in {
				t.Fatalf("English changed to %q", got)
			}
		})
	}
}

func TestDiscover_ClusterName(t *testing.T) {
	const path = "/apis/config.openshift.io/v1/infrastructures/cluster"
	tests := []struct{ name, status, want string }{
		{"API address", `{"apiServerURL":"https://api.lab.example.com:6443","infrastructureName":"lab-x7k"}`, "lab.example.com"},
		{"infrastructure name", `{"infrastructureName":"lab-x7k"}`, "lab-x7k"},
		{"not readable", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeAPI()
			api.objects = map[string]string{"/apis/route.openshift.io": `{}`}
			if tt.status != "" {
				api.objects[path] = fmt.Sprintf(`{"status":%s}`, tt.status)
			}
			if got := discoverWith(t, api).Cluster; got != tt.want {
				t.Fatalf("cluster = %q, want %q", got, tt.want)
			}
		})
	}
}

// The five incidents shown are the gravest, then the most frequent; the rest is
// one line that tells the platform from the applications.
func TestFirstPage_IncidentOrder(t *testing.T) {
	incident := func(workload, typ string, count int, failing bool, ago time.Duration) Incident {
		return Incident{Workload: workload, Level: LevelWorkload, Type: typ, Count: count, StillFailing: failing, Last: now.Add(-ago)}
	}
	node := Incident{Workload: "n1", Level: LevelNode, Type: IncidentNodeDown, Count: 1, Last: now.Add(-20 * time.Hour)}
	r := Report{GeneratedAt: now, Incidents: dayOfIncidents(
		incident("shop/job", IncidentExit, 900, true, 0),
		incident("shop/once", IncidentCrash, 1, false, time.Minute),
		incident("openshift-dns/dns", IncidentRestart, 2, false, time.Hour),
		incident("kube-system/proxy", IncidentRestart, 3, false, time.Hour),
		incident("shop/ended", IncidentOOM, 50, false, 2*time.Hour),
		incident("shop/rare", IncidentOOM, 7, true, time.Minute),
		incident("shop/often", IncidentCrash, 40, true, time.Hour),
		node,
	)}

	for lang, want := range map[string]string{LangEnglish: "and 3 more in the detail: 1 platform, 2 applications", LangFrench: "et 3 de plus dans le détail : 1 plateforme, 2 applications"} {
		p := Page(r, lang)

		got := strings.Join(mapped(p.Incidents, func(i PageIncident) string { return i.Target }), ",")
		if !strings.HasSuffix(got, " n1,shop/often,shop/rare,shop/ended,kube-system/proxy") {
			t.Errorf("%s order = %s", lang, got)
		}
		if md := renderFirstPage(p); !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
}

// frenchText matches accents and the French words a report could show.
var frenchText = regexp.MustCompile(`(?i)[àâçéèêëîïôùûœ]|\b(arrêt|panne|depuis|dernier|preuve|aucun|charge|plateforme|établi)\b`)

func TestBuild_Language(t *testing.T) {
	for _, tc := range []struct{ name, lang, title string }{
		{"English when nothing is set", "", "# RELIABILITY AUDIT:"},
		{"French when the instance asks for it", LangFrench, "# AUDIT DE FIABILITÉ :"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := brokenInput()
			in.Lang = tc.lang

			r, _ := Build(in, NewLedger())
			md := MarkdownIn(r, r.FirstPage.Lang)

			if !strings.HasPrefix(md, tc.title) {
				t.Fatalf("title: %.80s", md)
			}
			data, err := json.Marshal(r)
			if err != nil {
				t.Fatal(err)
			}
			if tc.lang == "" && (frenchText.MatchString(md) || frenchText.Match(data)) {
				t.Fatalf("French in the default report: %q %q", frenchText.FindString(md), frenchText.Find(data))
			}
		})
	}
}

// What the score leaves out is shown next to it, over the same period.
func TestFirstPage_UnannouncedRecurrencesNextToTheScore(t *testing.T) {
	loop := func(at time.Time) Input {
		return Input{Now: at, OOMKills: map[string]time.Time{"a/loop": at.Add(-time.Minute)}}
	}
	_, ledger := Build(loop(now), NewLedger())
	_, ledger = Build(loop(now.Add(15*time.Minute)), ledger)

	r, ledger := Build(loop(now.Add(30*time.Minute)), ledger)

	if r.FirstPage.Forecasts.Recurrences != 2 || r.FirstPage.Forecasts.Missed != 0 {
		t.Fatalf("forecasts = %+v", r.FirstPage.Forecasts)
	}
	for lang, want := range map[string]string{LangEnglish: "; out of the score, 2 recurrences nobody announced\n", LangFrench: " ; hors score, 2 récidives non annoncées\n"} {
		if md := renderFirstPage(Page(r, lang)); !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
	if old, _ := Build(Input{Now: now.Add(40 * 24 * time.Hour)}, ledger); old.FirstPage.Forecasts.Recurrences != 0 {
		t.Errorf("old recurrences still counted: %+v", old.FirstPage.Forecasts)
	}
}

// Only the failures of now and the dated risks come first. The configuration
// takes one line and does not change the state.
func TestFirstPage_ConfigurationIsOneLine(t *testing.T) {
	findings := make([]Risk, 7)
	for i := range findings {
		name := "a/w" + strconv.Itoa(i)
		findings[i] = Risk{ID: "W1", Card: CardNoMemoryLimit, Level: LevelWorkload, Target: name, Workload: name, Severity: SeverityWarning}
	}
	in := Input{Now: now, Coverage: seenCoverage(), Incidents: dayOfIncidents(), Findings: findings}

	r, _ := Build(in, NewLedger())

	if p := r.FirstPage; p.State != StateHealthy || len(p.Actions) != 0 || p.MoreActions != 0 || p.Configuration != 7 {
		t.Fatalf("page = %+v", p)
	}
	for lang, want := range map[string]string{
		LangEnglish: "## DO FIRST\n\nNothing.\n\nConfiguration: 7 points to review, see the technical detail.\n\n",
		LangFrench:  "## À FAIRE EN PREMIER\n\nRien.\n\nConfiguration : 7 points à revoir, voir le détail technique.\n\n",
	} {
		if md := renderFirstPage(Page(r, lang)); !strings.Contains(md, want) {
			t.Errorf("missing %q in:\n%s", want, md)
		}
	}
}

// A warning without a date is neither a failure nor a dated risk: it is
// counted, and the cluster is to watch.
func TestFirstPage_UndatedWarningsAreCounted(t *testing.T) {
	r := Report{GeneratedAt: now, Coverage: seenCoverage(), Ongoing: []Ongoing{
		{Card: "saturation", Kind: "predicted", Level: LevelWorkload, Target: "a/slow", Workload: "a/slow"},
		{Card: "pdb_blocks_drain", Kind: "detected", Level: LevelWorkload, Target: "a/pdb", Workload: "a/pdb"},
	}}

	p := Page(r, LangEnglish)

	if len(p.Actions) != 0 || p.Warnings != 2 || p.State != StateWatch || p.Reason != "nothing is failing, 2 points to watch" {
		t.Fatalf("page = %+v", p)
	}
	if md := renderFirstPage(p); !strings.Contains(md, "\nWarnings without a date: 2, see the technical detail.\n") {
		t.Fatalf("warnings not shown:\n%s", md)
	}
}

// Right after the install the history is shorter than one step: the header and
// the detail still give the same duration.
func TestFirstPage_CoversTheSamePeriodAsTheDetail(t *testing.T) {
	for depth, want := range map[time.Duration]string{time.Minute: "1 minute", 4 * time.Minute: "4 minutes", 48 * time.Hour: "2 days"} {
		h, _ := new(incidentLog).read(context.Background(), restartsProm(depth), true, Cluster{Now: now})
		r, _ := Build(Input{Now: now, Incidents: newIncidents(h, nil)}, NewLedger())

		md := Markdown(r)

		if !strings.Contains(md, "period covered "+want+"\n") || !strings.Contains(md, "Period covered: "+want+", from ") {
			t.Errorf("history of %s: header and detail do not both say %q:\n%s", depth, want, md)
		}
		if r.Incidents.Covered <= 0 || !r.Incidents.To.After(*r.Incidents.From) {
			t.Errorf("history of %s: covered %s, from %s to %s", depth, Human(time.Duration(r.Incidents.Covered)), r.Incidents.From, r.Incidents.To)
		}
	}
}
