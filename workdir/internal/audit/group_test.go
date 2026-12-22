package audit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func datedRisk(id, target, workload string, deadline time.Time) Risk {
	return Risk{ID: id, Level: LevelWorkload, Target: target, Workload: workload, Card: "card-" + id, Severity: SeverityCritical,
		Summary: "summary of " + id, Calibration: Ready, Deadline: &deadline, Action: "action of " + id,
		Evidence: []Evidence{{Query: "query-" + id, Value: "value-" + id}}}
}

func TestOneLineAndOneDeadlinePerWorkload(t *testing.T) {
	now := time.Date(2026, 12, 21, 11, 55, 0, 0, time.UTC)
	r, _ := Build(Input{ID: "p", Type: TypeAuditPass, Now: now, Risks: []Risk{
		datedRisk("W2", "bench/accel-leak-7d9-x/app", "bench/accel-leak", now.Add(5*time.Minute)),
		datedRisk("LIVE", "bench/accel-leak-7d9-x", "bench/accel-leak", now.Add(40*time.Minute)),
	}}, NewLedger())

	if len(r.Risks) != 1 {
		t.Fatalf("accel-leak has %d lines, want 1", len(r.Risks))
	}
	got := r.Risks[0]
	if got.ID != "LIVE" || got.Target != "bench/accel-leak" || !got.Deadline.Equal(now.Add(40*time.Minute)) {
		t.Fatalf("risk = %s %s %v", got.ID, got.Target, got.Deadline)
	}
	if !slices.Equal(got.Rules, []string{"LIVE", "W2"}) {
		t.Fatalf("rules = %v", got.Rules)
	}
	if !slices.Equal(got.Objects, []string{"bench/accel-leak-7d9-x", "bench/accel-leak-7d9-x/app"}) {
		t.Fatalf("objects = %v", got.Objects)
	}
	if !slices.ContainsFunc(got.Evidence, func(e Evidence) bool {
		return strings.Contains(e.Value, "summary of W2") && strings.Contains(e.Value, "value-W2")
	}) {
		t.Fatalf("W2 is not kept as evidence: %+v", got.Evidence)
	}
}

func TestReplicasOfAWorkloadKeepTheEarliestDeadline(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	risks := groupRisks([]Risk{
		datedRisk("W3", "a/web-1/c", "a/web", now.Add(9*time.Hour)),
		datedRisk("W3", "a/web-2/c", "a/web", now.Add(2*time.Hour)),
	})
	if len(risks) != 1 || !risks[0].Deadline.Equal(now.Add(2*time.Hour)) || !slices.Equal(risks[0].Rules, []string{"W3"}) {
		t.Fatalf("risks = %+v", risks)
	}
}

func TestADatedRiskComesBeforeACalibratingOne(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	withdrawnLive := withdrawn(datedRisk("LIVE", "a/web-1", "a/web", now), time.Minute, now)
	risks := groupRisks([]Risk{withdrawnLive, datedRisk("W2", "a/web-1/c", "a/web", now.Add(time.Hour))})
	if len(risks) != 1 || risks[0].ID != "W2" || risks[0].Deadline == nil {
		t.Fatalf("risks = %+v", risks)
	}
}

func TestOtherLevelsAreNotGrouped(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	disk := datedRisk("N1", "node-1:/var", "", now)
	disk.Level = LevelNode
	risks := groupRisks([]Risk{disk, {ID: "NS1", Level: LevelNamespace, Target: "a/quota/pods"}})
	if len(risks) != 2 || risks[0].Target != "node-1:/var" {
		t.Fatalf("risks = %+v", risks)
	}
}

func TestOngoingFailuresOfAWorkloadAreOneLine(t *testing.T) {
	got := groupOngoing([]Ongoing{
		{Card: "cpu_throttling", Level: LevelWorkload, Target: "a/web-1", Workload: "a/web", Kind: "detected", Impact: []string{"a/front"}, Evidence: []string{"throttled 80 %"}},
		{Card: CardCrashLoop, Level: LevelWorkload, Target: "a/web-1/c", Workload: "a/web", Kind: "detected", Evidence: []string{"12 restarts"}, Forgotten: true},
		{Card: CardOOMLoop, Level: LevelWorkload, Target: "a/web-2/c", Workload: "a/web", Kind: "detected", Evidence: []string{"OOMKilled"}, Action: "fix"},
	})
	if len(got) != 1 {
		t.Fatalf("got %d lines", len(got))
	}
	o := got[0]
	if o.Card != CardOOMLoop || o.Target != "a/web" || o.Action != "fix" || !o.Forgotten || !slices.Equal(o.Impact, []string{"a/front"}) {
		t.Fatalf("ongoing = %+v", o)
	}
	if !slices.Equal(o.Cards, []string{CardOOMLoop, CardCrashLoop, "cpu_throttling"}) || len(o.Evidence) != 3 || len(o.Objects) != 3 {
		t.Fatalf("cards %v, evidence %v, objects %v", o.Cards, o.Evidence, o.Objects)
	}
}

func TestARiskThatBecomesEvidenceIsNotResolved(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	peak := datedRisk("W2", "a/web-1/c", "a/web", now.Add(time.Hour))
	first, ledger := Build(Input{ID: "1", Now: now, Risks: []Risk{peak}}, NewLedger())
	second, _ := Build(Input{ID: "2", Now: now.Add(PassInterval), Previous: &first,
		Risks: []Risk{peak, datedRisk("LIVE", "a/web-1", "a/web", now.Add(time.Hour))}}, ledger)
	if len(second.Changes.Resolved) != 0 || !slices.Equal(second.Changes.New, []string{"LIVE|a/web"}) {
		t.Fatalf("changes = %+v", second.Changes)
	}
}
