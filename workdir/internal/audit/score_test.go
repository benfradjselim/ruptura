package audit

import (
	"encoding/json"
	"testing"
	"time"
)

func pass(t time.Time, ongoing []Ongoing, risks ...Risk) Input {
	return Input{ID: "p", Type: TypeAuditPass, Now: t, Ongoing: ongoing, Risks: risks}
}

func broken(card, workload string) Ongoing {
	return Ongoing{Card: card, Level: LevelWorkload, Target: workload, Workload: workload}
}

func live(card, workload string, deadline time.Time) Risk {
	early, late := deadline.Add(-5*time.Minute), deadline.Add(5*time.Minute)
	return Risk{ID: "LIVE", Card: card, Level: LevelWorkload, Target: workload, Workload: workload,
		Deadline: &deadline, DeadlineMin: &early, DeadlineMax: &late, Calibration: Ready}
}

func results(o Outcomes) map[string]string {
	out := map[string]string{}
	for _, i := range o.Items {
		out[i.Workload] = i.Result
	}
	return out
}

// Three workloads already broken at the previous pass come back under another
// card and another pod: they are the same failures, not missed ones.
func TestScore_OpenAtPreviousPassIsAlreadyOngoing(t *testing.T) {
	workloads := []string{"bench/oom-spike", "bench/shop-api", "bench/step-leak"}
	before, after := []Ongoing{}, []Ongoing{}
	for _, w := range workloads {
		before = append(before, broken("oom_killed", w))
		again := broken(CardOOMLoop, w)
		again.Target = w + "-7d9f-new/app"
		after = append(after, again)
	}
	_, ledger := Build(pass(now, nil), NewLedger())
	first, ledger := Build(pass(now.Add(PassInterval), before), ledger)
	if first.Outcomes.Missed != 3 {
		t.Fatalf("first pass with the failures: %+v", first.Outcomes)
	}

	got, _ := Build(pass(now.Add(2*PassInterval), after), ledger)

	if got.Outcomes.AlreadyOngoing != 3 || got.Outcomes.Missed != 0 || got.Outcomes.Predicted != 0 {
		t.Fatalf("outcomes = %+v", got.Outcomes)
	}
	for _, w := range workloads {
		if results(got.Outcomes)[w] != OutcomeAlreadyOngoing {
			t.Fatalf("%s = %q", w, results(got.Outcomes)[w])
		}
	}
}

// What is broken when Ruptura starts was not missed: it was there before.
func TestScore_FirstPassFailuresAreAlreadyOngoing(t *testing.T) {
	r, _ := Build(pass(now, []Ongoing{broken("oom_killed", "a/web")}), NewLedger())

	if r.Outcomes.AlreadyOngoing != 1 || r.Outcomes.Missed != 0 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
}

func TestScore_LiveForecastThenOOMIsPredicted(t *testing.T) {
	_, ledger := Build(pass(now, nil, live("saturation", "a/leak", now.Add(20*time.Minute))), NewLedger())
	killed := now.Add(18 * time.Minute)
	in := pass(now.Add(30*time.Minute), nil)
	in.OOMKills = map[string]time.Time{"a/leak": killed}

	r, _ := Build(in, ledger)

	if r.Outcomes.Predicted != 1 || r.Outcomes.Missed != 0 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
	item := r.Outcomes.Items[0]
	if !item.At.Equal(killed) || time.Duration(item.LeadTime) != 18*time.Minute {
		t.Fatalf("at %v, lead %v", item.At, time.Duration(item.LeadTime))
	}
	if item.Window == nil || !item.Window.From.Equal(now.Add(15*time.Minute)) || !item.Window.To.Equal(now.Add(25*time.Minute)) {
		t.Fatalf("window = %+v", item.Window)
	}
}

// A workload in a loop: a kill announced between two passes is predicted, one
// not announced stays out of the score but is counted as a recurrence.
func TestScore_RecurrencesOfAnOpenFailure(t *testing.T) {
	in := pass(now, []Ongoing{broken(CardOOMLoop, "a/leak")}, live("saturation", "a/leak", now.Add(10*time.Minute)))
	in.OOMKills = map[string]time.Time{"a/leak": now.Add(-time.Minute)}
	_, ledger := Build(in, NewLedger())

	in = pass(now.Add(15*time.Minute), []Ongoing{broken(CardOOMLoop, "a/leak")})
	in.OOMKills = map[string]time.Time{"a/leak": now.Add(9 * time.Minute)}
	r, ledger := Build(in, ledger)
	if r.Outcomes.Predicted != 1 || r.Outcomes.AlreadyOngoing != 0 {
		t.Fatalf("announced kill: %+v", r.Outcomes)
	}

	in = pass(now.Add(30*time.Minute), []Ongoing{broken(CardOOMLoop, "a/leak")})
	in.OOMKills = map[string]time.Time{"a/leak": now.Add(25 * time.Minute)}
	r, _ = Build(in, ledger)
	if r.Outcomes.AlreadyOngoing != 1 || r.Outcomes.Missed != 0 || r.Outcomes.Recurrences != 1 {
		t.Fatalf("kill without a forecast: %+v", r.Outcomes)
	}
}

func TestScore_SingleKillWithoutForecastIsMissed(t *testing.T) {
	_, ledger := Build(pass(now, nil), NewLedger())
	in := pass(now.Add(PassInterval), nil)
	in.OOMKills = map[string]time.Time{"a/spike": now.Add(5 * time.Minute)}

	r, _ := Build(in, ledger)

	if r.Outcomes.Missed != 1 || !r.Outcomes.Items[0].At.Equal(now.Add(5*time.Minute)) {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
}

// A forecast is false once its window is over by its own horizon, not a day.
func TestScore_ForecastWithoutFailureIsNotHappened(t *testing.T) {
	_, ledger := Build(pass(now, nil, live("saturation", "a/calm", now.Add(20*time.Minute))), NewLedger())
	r, ledger := Build(pass(now.Add(30*time.Minute), nil), ledger)
	if len(r.Outcomes.Items) != 0 {
		t.Fatalf("too early: %+v", r.Outcomes)
	}

	r, ledger = Build(pass(now.Add(2*time.Hour), nil), ledger)
	if r.Outcomes.NotHappened != 1 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
	if r, _ = Build(pass(now.Add(3*time.Hour), nil), ledger); len(r.Outcomes.Items) != 0 {
		t.Fatalf("counted twice: %+v", r.Outcomes)
	}
}

// A memory forecast does not take credit for a crash that is not an OOM.
func TestScore_MemoryForecastDoesNotMatchACrash(t *testing.T) {
	_, ledger := Build(pass(now, nil, live("saturation", "a/web", now.Add(20*time.Minute))), NewLedger())

	r, _ := Build(pass(now.Add(15*time.Minute), []Ongoing{broken("crash_loop", "a/web")}), ledger)

	if r.Outcomes.Missed != 1 || r.Outcomes.Predicted != 0 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
}

// A pass that could not read the failures does not close them.
func TestScore_IncompletePassKeepsFailuresOpen(t *testing.T) {
	failing := []Ongoing{broken("oom_killed", "a/web")}
	_, ledger := Build(pass(now, failing), NewLedger())
	blind := pass(now.Add(PassInterval), nil)
	blind.Incomplete = true
	_, ledger = Build(blind, ledger)

	r, _ := Build(pass(now.Add(2*PassInterval), failing), ledger)

	if r.Outcomes.AlreadyOngoing != 1 || r.Outcomes.Missed != 0 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
}

func TestSummarize_KeepsOneAlreadyOngoingPerWorkload(t *testing.T) {
	items := []Outcome{
		{Key: "container|a/web", Result: OutcomeMissed, At: now},
		{Key: "container|a/web", Result: OutcomeAlreadyOngoing, At: now.Add(time.Hour), Recurrences: 1},
		{Key: "container|a/db", Result: OutcomeAlreadyOngoing, At: now},
		{Key: "container|a/db", Result: OutcomeAlreadyOngoing, At: now.Add(time.Hour), Recurrences: 1},
	}

	got := summarize(items)

	if got.Missed != 1 || got.AlreadyOngoing != 1 || got.Recurrences != 2 || len(got.Items) != 2 {
		t.Fatalf("outcomes = %+v", got)
	}
}

// A ledger written before 8.10.1 is dropped as a whole: its predictions have
// no workload to compare with.
func TestDecodeLedger_OldFormat(t *testing.T) {
	old := []byte(`{"predictions":{"W3|a/p/c":{"key":"W3|a/p/c","id":"W3","target":"a/p/c"}},"scored":{"oom|a/p/c":"2026-12-16T12:00:00Z"}}`)

	if l, ok := decodeLedger(old); ok || len(l.Predictions) != 0 || l.Open != nil {
		t.Fatalf("old ledger kept: %+v", l)
	}

	_, ledger := Build(pass(now, []Ongoing{broken("oom_killed", "a/web")}), NewLedger())
	data, err := json.Marshal(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if l, ok := decodeLedger(data); !ok || len(l.Open) != 1 {
		t.Fatalf("ledger lost: %v %+v", ok, l)
	}
}

func TestOOMKills_LatestPerWorkload(t *testing.T) {
	first := running("a", "p1", "n1", Container{Name: "c", LastReason: "OOMKilled", LastEndedAt: now.Add(-time.Hour)})
	second := running("a", "p2", "n1", Container{Name: "c", LastReason: "OOMKilled", LastEndedAt: now.Add(-time.Minute)}, Container{Name: "d", LastReason: "Error", LastEndedAt: now})
	first.Owner, second.Owner = "web", "web"

	got := oomKills(Cluster{Pods: []Pod{first, second}})

	if len(got) != 1 || !got["a/web"].Equal(now.Add(-time.Minute)) {
		t.Fatalf("kills = %v", got)
	}
}

func TestWorkloadName(t *testing.T) {
	for in, want := range map[string]string{"shop/Deployment/web": "shop/web", "shop/web": "shop/web", "": ""} {
		if got := WorkloadRef(in); got != want {
			t.Fatalf("WorkloadRef(%q) = %q, want %q", in, got, want)
		}
	}
}

// A failure after the announced window is late: counted apart, never predicted.
func TestScore_FailureAfterItsWindowIsLate(t *testing.T) {
	// The window announced is from 15 to 25 minutes.
	for _, tc := range []struct {
		name  string
		after time.Duration
		want  string
	}{
		{"in the window", 25 * time.Minute, OutcomePredicted},
		{"after the window", 26 * time.Minute, OutcomeLate},
		{"long after the window", 56 * time.Minute, OutcomeMissed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ledger := Build(pass(now, nil, live("saturation", "a/leak", now.Add(20*time.Minute))), NewLedger())
			in := pass(now.Add(57*time.Minute), nil)
			in.OOMKills = map[string]time.Time{"a/leak": now.Add(tc.after)}

			r, _ := Build(in, ledger)

			var got []string
			for _, item := range r.Outcomes.Items {
				if item.Result != OutcomeNotHappened {
					got = append(got, item.Result)
				}
			}
			if len(got) != 1 || got[0] != tc.want {
				t.Fatalf("results = %v, want %s", got, tc.want)
			}
			if late := tc.want == OutcomeLate; late != (r.Outcomes.Late == 1) || late != (r.FirstPage.Forecasts.Late == 1) {
				t.Fatalf("late = %d in the outcomes, %d on the page", r.Outcomes.Late, r.FirstPage.Forecasts.Late)
			}
		})
	}
}

// With two forecasts of one failure, the one whose window holds it counts, even
// with a deadline further away.
func TestScore_ForecastInItsWindowWinsOverALateOne(t *testing.T) {
	forecast := func(id string, from, deadline, to int) Prediction {
		at := func(minutes int) time.Time { return now.Add(time.Duration(minutes) * time.Minute) }
		return Prediction{ID: id, Family: familyContainer, Subject: "a/leak", FirstSeen: now, Deadline: at(deadline), Window: Window{From: at(from), To: at(to)}}
	}
	predictions := map[string]Prediction{"late": forecast("late", 15, 20, 25), "open": forecast("open", 24, 40, 60)}

	got, found := matchPrediction(predictions, failure{family: familyContainer, subject: "a/leak", memory: true}, now.Add(26*time.Minute))

	if !found || got.ID != "open" {
		t.Fatalf("matched %q", got.ID)
	}
	if !predictions["late"].Scored || !predictions["open"].Scored {
		t.Fatal("a failure must close every forecast of it")
	}
}
