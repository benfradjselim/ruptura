package audit

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func at(d time.Duration) *time.Time { t := now.Add(d); return &t }

func leadOf(o Outcomes) Duration {
	for _, i := range o.Items {
		if i.Result == OutcomePredicted {
			return i.LeadTime
		}
	}
	return 0
}

func TestBuildSortsAndDiffs(t *testing.T) {
	prev := Report{ID: "r1",
		Risks:    []Risk{{ID: "W3", Target: "a/p/c", Level: LevelWorkload, Calibration: Calibrating}, {ID: "N1", Target: "n1:/", Level: LevelNode, Calibration: Ready}},
		Findings: []Risk{{ID: "NS2", Target: "old", Level: LevelNamespace}},
	}
	in := Input{ID: "r2", Type: TypeDaily, Now: now, Previous: &prev,
		Risks: []Risk{
			{ID: "N1", Target: "n1:/", Level: LevelNode, Calibration: Ready, Deadline: at(time.Hour)},
			{ID: "W3", Target: "a/p/c", Level: LevelWorkload, Calibration: Ready, Deadline: at(5 * time.Hour)},
			{ID: "W3", Target: "a/q/c", Level: LevelWorkload, Calibration: Ready, Deadline: at(2 * time.Hour)},
		},
		Findings: []Risk{{ID: "C1", Target: "a/pdb", Level: LevelCluster}},
	}

	r, _ := Build(in, NewLedger())

	if got := ids(r.Risks); got != "W3:a/q/c,W3:a/p/c,N1:n1:/" {
		t.Fatalf("order = %s", got)
	}
	if strings.Join(r.Changes.Calibrated, ",") != "W3|a/p/c" {
		t.Fatalf("calibrated = %v", r.Changes.Calibrated)
	}
	if strings.Join(r.Changes.New, ",") != "C1|a/pdb,W3|a/q/c" || strings.Join(r.Changes.Resolved, ",") != "NS2|old" {
		t.Fatalf("changes = %+v", r.Changes)
	}
	if r.Coverage.CalibratedPercent != 100 || r.Changes.Empty() {
		t.Fatalf("coverage %+v changes %+v", r.Coverage, r.Changes)
	}
}

func TestOutcomesPredictedMissedNotHappened(t *testing.T) {
	ledger := NewLedger()
	_, ledger = Build(Input{ID: "r1", Now: now, Risks: []Risk{
		{ID: "W3", Target: "a/leak-1/c", Level: LevelWorkload, Calibration: Ready, Deadline: at(2 * time.Hour)},
		{ID: "N1", Target: "n1:/var", Level: LevelNode, Calibration: Ready, Deadline: at(time.Hour)},
	}}, ledger)

	later := now.Add(90 * time.Minute)
	r, ledger := Build(Input{ID: "r2", Now: later, Ongoing: []Ongoing{
		{Card: CardOOMLoop, Target: "a/leak-1/c", Level: LevelWorkload},
		{Card: CardQuotaExhausted, Target: "b/q", Level: LevelNamespace},
		{Card: "image-pull-failure", Target: "c/x", Level: LevelWorkload},
	}}, ledger)

	if r.Outcomes.Predicted != 1 || r.Outcomes.Missed != 1 || r.Outcomes.NotHappened != 0 {
		t.Fatalf("outcomes = %+v", r.Outcomes)
	}
	if time.Duration(leadOf(r.Outcomes)) != 90*time.Minute {
		t.Fatalf("lead = %v", leadOf(r.Outcomes))
	}

	r, _ = Build(Input{ID: "r3", Now: now.Add(30 * time.Hour)}, ledger)
	if r.Outcomes.NotHappened != 1 || r.Outcomes.Predicted != 0 {
		t.Fatalf("outcomes later = %+v", r.Outcomes)
	}
}

func TestReportJSONAndMarkdown(t *testing.T) {
	r, _ := Build(Input{ID: "r1", Type: TypeInitial, Now: now,
		Coverage: Coverage{Platform: "kubernetes", Nodes: 3},
		Ongoing:  []Ongoing{{Card: CardCrashLoop, Level: LevelWorkload, Target: "a/p/c", Action: "fix"}},
		Risks:    []Risk{{ID: "W3", Level: LevelWorkload, Target: "a/p/c", Calibration: Calibrating, ReadyAt: at(72 * time.Hour), History: Duration(time.Hour)}},
		Findings: []Risk{{ID: "C1", Level: LevelCluster, Target: "a/pdb", Summary: "blocks drains"}},
	}, NewLedger())

	data, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	var back Report
	if err := json.Unmarshal(data, &back); err != nil || time.Duration(back.Risks[0].History) != time.Hour {
		t.Fatalf("round trip: %v %+v", err, back.Risks)
	}
	md := Markdown(r)
	for _, want := range []string{"## Ongoing failures", "## Risks with a deadline", "## Configuration findings", "deadline available in about 3 days", "calibrating: 0 %"} {
		if !strings.Contains(md, want) {
			t.Fatalf("markdown lacks %q:\n%s", want, md)
		}
	}
	if strings.Index(md, "## Ongoing") > strings.Index(md, "## Risks") || strings.Index(md, "## Risks") > strings.Index(md, "## Configuration") {
		t.Fatal("sections out of order")
	}
}

func TestOutcomesCountRecurrences(t *testing.T) {
	risk := Risk{ID: "W3", Target: "a/leak/c", Level: LevelWorkload, Calibration: Ready}
	oom := Ongoing{Card: CardOOMLoop, Target: "a/leak/c", Level: LevelWorkload}
	ledger := NewLedger()
	r1 := risk
	r1.Deadline = at(time.Hour)
	_, ledger = Build(Input{ID: "r1", Now: now, Risks: []Risk{r1}}, ledger)
	r, ledger := Build(Input{ID: "r2", Now: now.Add(time.Hour), Ongoing: []Ongoing{oom}}, ledger)
	if r.Outcomes.Predicted != 1 {
		t.Fatalf("first failure: %+v", r.Outcomes)
	}
	// Still ongoing: not counted twice.
	r, ledger = Build(Input{ID: "r3", Now: now.Add(2 * time.Hour), Ongoing: []Ongoing{oom}}, ledger)
	if r.Outcomes.AlreadyOngoing != 1 || len(r.Outcomes.Items) != 1 {
		t.Fatalf("ongoing failure counted again: %+v", r.Outcomes)
	}
	// Resolved, announced again, then back: a second prediction.
	r4 := risk
	r4.Deadline = at(5 * time.Hour)
	_, ledger = Build(Input{ID: "r4", Now: now.Add(3 * time.Hour), Risks: []Risk{r4}}, ledger)
	r, _ = Build(Input{ID: "r5", Now: now.Add(4 * time.Hour), Ongoing: []Ongoing{oom}}, ledger)
	if r.Outcomes.Predicted != 1 || leadOf(r.Outcomes) != Duration(time.Hour) {
		t.Fatalf("recurrence: %+v", r.Outcomes)
	}
}

// A risk born after the last written report and calibrated since the previous
// pass is listed as calibrated, not only as new.
func TestCalibratedAgainstPreviousPass(t *testing.T) {
	written := Report{ID: "initial"}
	pass := Report{ID: "pass", Risks: []Risk{{ID: "N1", Target: "n:/fill", Level: LevelNode, Calibration: Calibrating}}}
	in := Input{ID: "now", Now: now, Previous: &written, PreviousPass: &pass,
		Risks: []Risk{{ID: "N1", Target: "n:/fill", Level: LevelNode, Calibration: Ready, Deadline: at(3 * time.Hour)}}}

	r, _ := Build(in, NewLedger())

	if strings.Join(r.Changes.Calibrated, ",") != "N1|n:/fill" {
		t.Fatalf("calibrated = %v", r.Changes.Calibrated)
	}
	if strings.Join(r.Changes.New, ",") != "N1|n:/fill" || r.Changes.Previous != "initial" {
		t.Fatalf("changes = %+v", r.Changes)
	}

	in.PreviousPass = &Report{ID: "pass", Risks: in.Risks}
	if r, _ := Build(in, NewLedger()); len(r.Changes.Calibrated) != 0 {
		t.Fatalf("already ready at the previous pass, calibrated = %v", r.Changes.Calibrated)
	}
}
