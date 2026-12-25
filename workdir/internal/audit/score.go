package audit

import (
	"cmp"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"time"
)

// Families tie a failure to the risks that should have announced it. Failures
// of other families are detect-only and stay out of the outcomes.
const (
	familyContainer = "container"
	familyDisk      = "disk"
	familyQuota     = "quota"
)

const (
	// graceMin and graceMax bound how late after its window a failure still
	// counts as announced, but late. Between them the grace is the horizon of
	// the prediction, so a forecast 20 minutes ahead is not tied to a failure
	// the next day.
	graceMin = 2 * PassInterval
	graceMax = 24 * time.Hour

	liveID = "LIVE"
)

// Prediction is a ready risk remembered across reports, to score outcomes.
type Prediction struct {
	Key     string `json:"key"`
	ID      string `json:"id"`
	Card    string `json:"card"`
	Family  string `json:"family"`
	Subject string `json:"subject"`
	// FirstSeen is the pass that first announced it. The window is the one
	// announced then, not a later one.
	FirstSeen time.Time `json:"firstSeen"`
	Deadline  time.Time `json:"deadline"`
	Window    Window    `json:"window"`
	Scored    bool      `json:"scored,omitempty"`
}

// grace is how long after its window the prediction can still come true, late.
func (p Prediction) grace() time.Duration {
	return min(max(p.Window.To.Sub(p.FirstSeen), graceMin), graceMax)
}

func (p Prediction) late(at time.Time) bool { return at.After(p.Window.To) }

func (p Prediction) expired(at time.Time) bool { return at.After(p.Window.To.Add(p.grace())) }

// Ledger holds the predictions, and the failures open at the previous pass
// with the time of their last occurrence. Open is nil before the first pass.
type Ledger struct {
	Predictions map[string]Prediction `json:"predictions"`
	Open        map[string]time.Time  `json:"open"`
	// Since is when the scoring started; Results are what it gave since, for
	// ledgerKeep at most.
	Since   time.Time `json:"since"`
	Results []Result  `json:"results,omitempty"`
	// Scope is the key of the report scope it scores, empty for the cluster.
	Scope string `json:"scope,omitempty"`
}

// Result is one scored forecast or failure, kept across passes. The
// recurrences of a pass nobody announced share one result, with their Count.
type Result struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"`
	Count  int       `json:"count,omitempty"`
}

// with returns the ledger with the scored outcomes of a pass added.
func (l Ledger) with(items []Outcome, now time.Time) Ledger {
	if l.Since.IsZero() {
		l.Since = now
	}
	l.Results = slices.Clone(l.Results)
	recurrences := 0
	for _, item := range items {
		recurrences += item.Recurrences
		if item.Result != OutcomeAlreadyOngoing {
			l.Results = append(l.Results, Result{At: now, Result: item.Result})
		}
	}
	if recurrences > 0 {
		l.Results = append(l.Results, Result{At: now, Result: OutcomeAlreadyOngoing, Count: recurrences})
	}
	return l
}

// recentResults are the results of the last ledgerKeep.
func (l Ledger) recentResults(now time.Time) []Result {
	var out []Result
	for _, r := range l.Results {
		if now.Sub(r.At) < ledgerKeep {
			out = append(out, r)
		}
	}
	return out
}

// forecasts counts the recent results.
func (l Ledger) forecasts(now time.Time) Forecasts {
	out := Forecasts{Since: l.Since, Period: Duration(min(now.Sub(l.Since), ledgerKeep))}
	for _, r := range l.recentResults(now) {
		switch r.Result {
		case OutcomePredicted:
			out.Predicted++
		case OutcomeLate:
			out.Late++
		case OutcomeMissed:
			out.Missed++
		case OutcomeNotHappened:
			out.FalseAlerts++
		case OutcomeAlreadyOngoing:
			out.Recurrences += r.Count
		}
	}
	return out
}

// NewLedger returns an empty ledger.
func NewLedger() Ledger { return Ledger{Predictions: map[string]Prediction{}} }

// decodeLedger reads a stored ledger. One written before 8.10.1 has no open
// failures and no subject per prediction: it is dropped.
func decodeLedger(data []byte) (Ledger, bool) {
	var l Ledger
	if json.Unmarshal(data, &l) != nil || l.Predictions == nil || l.Open == nil {
		return NewLedger(), false
	}
	return l, true
}

// failure is one failing subject at a pass, whatever cards name it.
type failure struct {
	key     string
	family  string
	subject string
	memory  bool
	// at is the time of its last occurrence, zero when unknown.
	at time.Time
}

// score compares the failures of a pass with the predictions of the passes
// before, then records the new predictions. It returns a new ledger.
func score(in Input, risks []Risk, ongoing []Ongoing, before Ledger) (Outcomes, Ledger) {
	ledger := Ledger{Predictions: make(map[string]Prediction, len(before.Predictions)), Open: map[string]time.Time{}, Since: before.Since, Results: before.Results, Scope: before.Scope}
	for k, v := range before.Predictions {
		ledger.Predictions[k] = v
	}
	failures := currentFailures(in.Now, ongoing, in.OOMKills)
	if in.Incomplete {
		for key, at := range before.Open {
			ledger.Open[key] = at
		}
	}
	var items []Outcome
	for _, key := range sortedKeys(failures) {
		f := failures[key]
		last, wasOpen := before.Open[key]
		items = append(items, outcomeOf(f, in.Now, last, wasOpen, before.Open == nil, ledger.Predictions))
		ledger.Open[key] = lastOccurrence(f, last, in.Now)
	}
	items = append(items, expire(in.Now, failures, ledger.Predictions)...)
	record(in.Now, risks, ledger.Predictions)
	sort.Slice(items, func(i, j int) bool { return items[i].Key < items[j].Key })
	return count(items), ledger.with(items, in.Now)
}

// lastOccurrence is what the next pass compares a failure with.
func lastOccurrence(f failure, last, now time.Time) time.Time {
	switch {
	case f.at.After(last):
		return f.at
	case !last.IsZero():
		return last
	}
	return now
}

// currentFailures groups what is failing by family and subject. A workload
// killed for memory within recurrentWithin is failing, even when it runs again.
func currentFailures(now time.Time, ongoing []Ongoing, kills map[string]time.Time) map[string]failure {
	out := map[string]failure{}
	add := func(f failure) {
		f.key = f.family + "|" + f.subject
		known := out[f.key]
		f.memory = f.memory || known.memory
		if known.at.After(f.at) {
			f.at = known.at
		}
		out[f.key] = f
	}
	for _, o := range ongoing {
		if family := familyOfFailure(o); family != "" {
			add(failure{family: family, subject: subject(o.Workload, o.Target), memory: isMemoryCard(o.Card)})
		}
	}
	for workload, at := range kills {
		if now.Sub(at) < recurrentWithin {
			add(failure{family: familyContainer, subject: workload, memory: true, at: at})
		}
	}
	return out
}

// outcomeOf scores one failure. An announced one is predicted, or late after
// its window, even on a workload already failing. Without an announcement it is missed when it is
// new, and already ongoing when it was open at the previous pass, or when
// nothing was watched before this pass.
func outcomeOf(f failure, now, last time.Time, wasOpen, firstPass bool, predictions map[string]Prediction) Outcome {
	happened := f.at
	if happened.IsZero() {
		happened = now
	}
	out := Outcome{Key: f.key, Workload: f.subject, At: happened}
	again := wasOpen && f.at.After(last)
	if !wasOpen || again {
		if p, ok := matchPrediction(predictions, f, happened); ok {
			window := p.Window
			out.Result, out.Window, out.LeadTime = OutcomePredicted, &window, Duration(happened.Sub(p.FirstSeen))
			if p.late(happened) {
				out.Result = OutcomeLate
			}
			return out
		}
	}
	if !wasOpen && !firstPass {
		out.Result = OutcomeMissed
		return out
	}
	out.Result = OutcomeAlreadyOngoing
	if again {
		out.Recurrences = 1
	}
	return out
}

// matchPrediction returns the prediction whose deadline is nearest to the
// failure, one whose window is not over first, and marks every prediction of
// that failure as scored: one failure has one outcome.
func matchPrediction(predictions map[string]Prediction, f failure, happened time.Time) (Prediction, bool) {
	var best Prediction
	found := false
	for _, key := range sortedKeys(predictions) {
		p := predictions[key]
		if p.Scored || !p.announces(f) || !happened.After(p.FirstSeen) || p.expired(happened) {
			continue
		}
		closer := cmp.Or(compareBool(!p.late(happened), !best.late(happened)), cmp.Compare(p.Deadline.Sub(happened).Abs(), best.Deadline.Sub(happened).Abs()))
		if !found || closer < 0 {
			best, found = p, true
		}
		p.Scored = true
		predictions[key] = p
	}
	return best, found
}

// announces reports whether the prediction is about this failure. A memory
// forecast does not announce a crash that is not an OOM kill.
func (p Prediction) announces(f failure) bool {
	if p.Family != f.family {
		return false
	}
	if p.Family == familyContainer {
		return p.Subject == f.subject && (f.memory || !isMemoryRisk(p.ID, p.Card))
	}
	return p.Subject == f.subject || (p.Family == familyDisk && sameNode(p.Subject, f.subject))
}

// sameNode reports whether two disk subjects are the same node, when one of
// them names no filesystem: node:/mountpoint is a risk of a filesystem,
// node/DiskPressure a failure of the whole node.
func sameNode(a, b string) bool {
	if strings.Contains(a, ":") && strings.Contains(b, ":") {
		return false
	}
	return nodeName(a) == nodeName(b)
}

func nodeName(subject string) string {
	if i := strings.IndexAny(subject, ":/"); i >= 0 {
		return subject[:i]
	}
	return subject
}

// expire closes the predictions whose time is over. When the failure they
// announce is open but has no known time, nobody can tell whether it came
// back, so the prediction is dropped without an outcome.
func expire(now time.Time, failures map[string]failure, predictions map[string]Prediction) []Outcome {
	var out []Outcome
	for _, key := range sortedKeys(predictions) {
		p := predictions[key]
		if p.Scored || !p.expired(now) {
			continue
		}
		p.Scored = true
		predictions[key] = p
		if f, open := failures[p.Family+"|"+p.Subject]; open && f.at.IsZero() {
			continue
		}
		window := p.Window
		out = append(out, Outcome{Key: p.Family + "|" + p.Subject, Workload: p.Subject, Result: OutcomeNotHappened, At: now, Window: &window})
	}
	return out
}

// record remembers the ready risks. A risk already announced keeps its first
// date until it is scored; then a new announcement is a new prediction.
func record(now time.Time, risks []Risk, predictions map[string]Prediction) {
	for _, r := range risks {
		family := familyOfRisk(r)
		if r.Calibration != Ready || r.Deadline == nil || family == "" {
			continue
		}
		key := r.ID + "|" + subject(r.Workload, r.Target)
		if p, known := predictions[key]; known && !p.Scored {
			continue
		}
		window := Window{From: *r.Deadline, To: *r.Deadline}
		if r.DeadlineMin != nil {
			window.From = *r.DeadlineMin
		}
		if r.DeadlineMax != nil {
			window.To = *r.DeadlineMax
		}
		predictions[key] = Prediction{Key: key, ID: r.ID, Card: r.Card, Family: family, Subject: subject(r.Workload, r.Target),
			FirstSeen: now, Deadline: *r.Deadline, Window: window}
	}
}

func subject(workload, target string) string {
	if workload != "" {
		return workload
	}
	return target
}

// count adds up the items of each result.
func count(items []Outcome) Outcomes {
	out := Outcomes{Items: items}
	for _, item := range items {
		out.Recurrences += item.Recurrences
		switch item.Result {
		case OutcomePredicted:
			out.Predicted++
		case OutcomeLate:
			out.Late++
		case OutcomeMissed:
			out.Missed++
		case OutcomeNotHappened:
			out.NotHappened++
		case OutcomeAlreadyOngoing:
			out.AlreadyOngoing++
		}
	}
	return out
}

// summarize adds up the outcomes of several passes. A failure open for the
// whole period is listed once, and not at all when the period also has its
// start; its recurrences are always counted.
func summarize(items []Outcome) Outcomes {
	scored := map[string]bool{}
	recurrences := 0
	for _, item := range items {
		recurrences += item.Recurrences
		if item.Result == OutcomePredicted || item.Result == OutcomeLate || item.Result == OutcomeMissed {
			scored[item.Key] = true
		}
	}
	open := map[string]int{}
	var kept []Outcome
	for _, item := range items {
		if item.Result != OutcomeAlreadyOngoing {
			kept = append(kept, item)
			continue
		}
		if scored[item.Key] {
			continue
		}
		if i, listed := open[item.Key]; listed {
			item.Recurrences += kept[i].Recurrences
			kept[i] = item
			continue
		}
		open[item.Key] = len(kept)
		kept = append(kept, item)
	}
	out := count(kept)
	out.Recurrences = recurrences
	return out
}

// familyOfRisk is the family a risk announces, empty when nothing can confirm
// it. W1 is left out: its date is the one of its node, not of the workload.
func familyOfRisk(r Risk) string {
	switch r.ID {
	case "W2", "W3", liveID:
		return familyContainer
	case "N1":
		return familyDisk
	case "NS1":
		return familyQuota
	}
	return ""
}

// familyOfFailure is the family of a detected failure. A forecast without a
// date is not a failure.
func familyOfFailure(o Ongoing) string {
	c := strings.ToLower(o.Card)
	switch {
	case o.Kind == "predicted":
		return ""
	case isMemoryCard(o.Card), strings.Contains(c, "crash"), strings.Contains(c, "recurrent"):
		return familyContainer
	case strings.Contains(c, "filesystem") || strings.Contains(c, "disk"):
		return familyDisk
	case strings.Contains(c, "quota"):
		return familyQuota
	}
	return ""
}

func isMemoryCard(card string) bool {
	c := strings.ToLower(card)
	return strings.Contains(c, "oom") || strings.Contains(c, "memory") || c == "saturation"
}

// isMemoryRisk reports whether a container risk is about memory. Only the
// recurrent failure forecast of the engine is not.
func isMemoryRisk(id, card string) bool {
	return id != liveID || !strings.Contains(strings.ToLower(card), "recurrent")
}

// oomKills is the last OOM kill of each workload.
func oomKills(c Cluster) map[string]time.Time {
	out := map[string]time.Time{}
	for _, p := range c.Pods {
		for _, ct := range p.Containers {
			if ct.LastReason == "OOMKilled" && ct.LastEndedAt.After(out[p.Workload()]) {
				out[p.Workload()] = ct.LastEndedAt
			}
		}
	}
	return out
}

// WorkloadRef turns the engine's namespace/Kind/name into the namespace/name
// the audit uses.
func WorkloadRef(engine string) string {
	parts := strings.SplitN(engine, "/", 3)
	if len(parts) != 3 {
		return engine
	}
	return parts[0] + "/" + parts[2]
}
