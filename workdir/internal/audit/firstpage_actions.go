package audit

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"
)

// candidate is a failure or a risk that can ask for an action.
type candidate struct {
	card, level, target, workload string
	evidence                      []string
	history                       time.Duration
	impact                        []string
	impactProven                  bool
	advised                       string
	command                       string
	acknowledged                  bool
	severity                      int
	// when is now for a detected state, the deadline for a dated risk, zero for
	// the rest.
	when time.Time
	// dated marks a risk with a deadline.
	dated bool
	// failing marks something that does not work now.
	failing bool
	// outage is a failure that stops the service, not one that slows it down
	// or announces a stop.
	outage bool
}

var severityRank = map[string]int{SeverityCritical: 0, SeverityWarning: 1, SeverityInfo: 2}

// blockedChanges are detected states where the service still works.
var blockedChanges = map[string]bool{"pdb_blocks_drain": true, "hpa_maxed_out": true}

// degradations are detected states where the workload or the node still works,
// slower, with errors or close to a limit. Any other failure is an outage.
var degradations = map[string]bool{
	"cpu_throttling": true, "memory_beyond_usual": true, "saturation": true, "memory_leak_to_oom": true,
	"replica_divergence": true, "release_regression": true, "rollout_stuck": true, "recurrent_failure": true,
	"error_budget_burn": true, "dependency_call_failures": true, "log_exception_burst": true, "monitoring_target_down": true,
	"clock_not_synchronised": true, "tcp_retransmits": true, "conntrack_table_full": true, "too_many_pods": true,
	"node_filesystem_filling": true, "node_memory_exhaustion": true, "node_capacity_exhausted": true, "inode_exhaustion": true,
	"pid_exhaustion": true, "persistent_volume_filling": true, "ephemeral_storage_eviction": true, "quota_exhaustion": true,
	"etcd_slow_disk": true, "etcd_database_quota": true, "apiserver_errors_latency": true, "certificate_expiry": true,
	"cluster_operator_degraded": true, "machine_config_pool_degraded": true,
}

// pageCandidates lists the failures of now and the dated risks, most urgent
// first, once per workload or target, and counts the warnings without a date
// on other targets. The configuration and the risks still calibrating are left
// to the detail of the report.
func pageCandidates(r Report) ([]candidate, int) {
	var all []candidate
	for _, o := range slices.Concat(r.Ongoing, r.Ruptura.Ongoing) {
		all = append(all, fromOngoing(o, r.GeneratedAt))
	}
	for _, k := range slices.Concat(r.Risks, r.Ruptura.Risks) {
		if k.Calibration != Calibrating && (k.Deadline != nil || k.Severity != SeverityInfo) {
			all = append(all, fromRisk(k))
		}
	}
	urgent, others := partition(all, candidate.comesFirst)
	slices.SortStableFunc(urgent, compareCandidates)
	urgent = oncePerSubject(urgent)
	return urgent, len(oncePerSubject(slices.Concat(urgent, others))) - len(urgent)
}

// comesFirst reports a failure of now or a dated risk.
func (c candidate) comesFirst() bool { return c.failing || c.dated }

func oncePerSubject(all []candidate) []candidate {
	seen := map[string]bool{}
	var out []candidate
	for _, c := range all {
		if key := subject(c.workload, c.target); !seen[key] {
			seen[key] = true
			out = append(out, c)
		}
	}
	return out
}

func fromOngoing(o Ongoing, now time.Time) candidate {
	c := candidate{card: o.Card, level: o.Level, target: o.Target, workload: o.Workload, evidence: o.Evidence, impact: o.Impact,
		impactProven: o.ImpactProven, advised: o.Action, command: commandOf(o.Advice), acknowledged: o.Acknowledged, severity: severityRank[SeverityWarning]}
	if o.Kind != "predicted" {
		c.when = now
		c.failing = !blockedChanges[problemKey(o.Card)]
		c.outage = isOutage(o)
	}
	if c.failing {
		c.severity = severityRank[SeverityCritical]
	}
	return c
}

// isOutage reports whether a workload, a node or the cluster stopped working.
func isOutage(o Ongoing) bool {
	key := problemKey(o.Card)
	return o.Kind != "predicted" && !blockedChanges[key] && !degradations[key]
}

func fromRisk(k Risk) candidate {
	c := candidate{card: k.Card, level: k.Level, target: k.Target, workload: k.Workload, history: time.Duration(k.History), impact: k.Impact,
		impactProven: k.ImpactProven, advised: k.Action, command: commandOf(k.Advice), acknowledged: k.Acknowledged, severity: severityRank[k.Severity]}
	if k.Deadline != nil {
		c.when, c.dated = *k.Deadline, true
	}
	for _, e := range firstEvidence(k.Evidence) {
		c.evidence = append(c.evidence, e.Value)
	}
	return c
}

func firstEvidence(all []Evidence) []Evidence { return all[:min(len(all), 1)] }

func commandOf(a *Advice) string {
	if a == nil {
		return ""
	}
	return a.Command
}

// compareCandidates puts what the owner already knows last and an outage before
// anything that still works, then orders by proven impact, nearest deadline and
// severity.
func compareCandidates(a, b candidate) int {
	return cmp.Or(
		compareBool(!a.acknowledged, !b.acknowledged),
		compareBool(a.outage, b.outage),
		compareBool(a.impactProven && !a.when.IsZero(), b.impactProven && !b.when.IsZero()),
		compareBool(!a.when.IsZero(), !b.when.IsZero()),
		a.when.Compare(b.when),
		cmp.Compare(a.severity, b.severity),
		compareBool(a.impactProven, b.impactProven),
		cmp.Compare(a.target, b.target),
	)
}

func (c candidate) name(lang string) string { return plainTarget(lang, c.level, c.target, c.workload) }

func (c candidate) action(lang string) PageAction {
	return PageAction{Target: c.name(lang), Problem: problemText(lang, c.card), Evidence: c.evidenceText(lang),
		Impact: c.impactText(lang), ImpactProven: c.impactProven, Action: translate(lang, c.advised), Command: c.command, Acknowledged: c.acknowledged}
}

// evidenceText gives the first two measures, and the time they cover.
func (c candidate) evidenceText(lang string) string {
	if len(c.evidence) == 0 {
		return pageWords[lang].noEvidence
	}
	shown := mapped(c.evidence[:min(len(c.evidence), 2)], func(e string) string { return shorten(translate(lang, e)) })
	text := strings.Join(shown, pageWords[lang].semicolon)
	if c.history <= 0 || strings.Contains(c.evidence[0], Human(c.history)) {
		return text
	}
	return text + fmt.Sprintf(pageWords[lang].over, translate(lang, Human(c.history)))
}

func (c candidate) impactText(lang string) string {
	if !c.impactProven || len(c.impact) == 0 {
		return translateUnknownImpact(lang)
	}
	text := translate(lang, c.impact[0])
	if more := len(c.impact) - 1; more > 0 {
		text += fmt.Sprintf(pageWords[lang].andMore, more)
	}
	return text
}

func translateUnknownImpact(lang string) string {
	if lang == LangFrench {
		return "non établi"
	}
	return impactUnknown
}

// essential are the readings without which nobody can say all is well.
var essential = []string{"pods", gapEngine, gapStarts, "metrics"}

// pageState sums the cluster up in one word and one sentence.
func pageState(lang string, r Report, actions []candidate, warnings int, incidents []Incident, upcoming []Risk) (string, string) {
	words := pageWords[lang]
	failing := slices.DeleteFunc(slices.Clone(actions), func(c candidate) bool { return !c.failing })
	if len(failing) > 0 {
		return StateCritical, words.failing(len(failing), failing[0].name(lang))
	}
	if len(upcoming) > 0 && upcoming[0].Deadline.Sub(r.GeneratedAt) <= urgentWithin {
		next := upcoming[0]
		return StateCritical, fmt.Sprintf(words.expected, plainTarget(lang, next.Level, next.Target, next.Workload), next.Deadline.UTC().Format(pageTime))
	}
	var unread []string
	for _, g := range r.Coverage.NotSeen {
		if slices.Contains(essential, g.What) {
			unread = append(unread, translate(lang, g.What))
		}
	}
	if len(unread) > 0 {
		return StateWatch, fmt.Sprintf(words.unread, strings.Join(unread, ", "))
	}
	for _, i := range incidents {
		if i.Type != endedWithoutError && r.GeneratedAt.Sub(i.Last) <= urgentWithin {
			return StateWatch, fmt.Sprintf(words.recent, plainTarget(lang, i.Level, i.Workload, i.Workload))
		}
	}
	if n := len(actions) + warnings; n > 0 {
		return StateWatch, words.toWatch(n)
	}
	if n := len(pageGaps(r)); n > 0 {
		return StateHealthy, words.healthy + words.unchecked
	}
	return StateHealthy, words.healthy
}
