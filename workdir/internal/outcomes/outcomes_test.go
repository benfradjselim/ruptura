package outcomes

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/journal"
)

var t0 = time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)

func min(m int) time.Time { return t0.Add(time.Duration(m) * time.Minute) }

type mem struct{ alerts map[string]Alert }

func (m *mem) PutAlert(a Alert) error { m.alerts[a.ID] = a; return nil }

// The wiring test of the resolver: known alerts and known failures must give
// exactly the known outcomes.
func TestResolve(t *testing.T) {
	store := &mem{alerts: map[string]Alert{}}
	r := New(store)
	views := []View{
		{Level: "workload", Target: "shop/Deployment/api", Workload: "shop/Deployment/api", Mode: "saturation", Kind: KindPredicted, ETASeconds: 20 * 60},
		{Level: "workload", Target: "shop/Deployment/web", Workload: "shop/Deployment/web", Mode: "saturation", Kind: KindPredicted, ETASeconds: 10 * 60},
		{Level: "workload", Target: "shop/Deployment/pay", Workload: "shop/Deployment/pay", Mode: "crash_loop", Kind: KindDetected},
		{Level: "node", Target: "n1", Mode: "made_up_mode", Kind: KindPredicted, ETASeconds: 600},
	}
	r.Observe(views, min(0))
	r.Observe(views[:2], min(1)) // seen again: no new alert
	failures := []journal.Entry{
		{ID: "f1", Type: journal.TypeOOMKilled, Level: "pod", Target: "shop/api-1/api", Workload: "shop/Deployment/api", Start: min(15)},
		{ID: "f2", Type: journal.TypeOOMKilled, Level: "pod", Target: "shop/db-0/db", Workload: "shop/StatefulSet/db", Start: min(30)},
	}
	r.Resolve(failures, min(16))
	byTarget := map[string]Alert{}
	for _, a := range store.alerts {
		byTarget[a.Target] = a
	}
	if len(store.alerts) != 4 {
		t.Fatalf("alerts = %d, want 4", len(store.alerts))
	}
	if a := byTarget["shop/Deployment/api"]; a.Outcome != OutcomeTruePositive || a.LeadSeconds != 15*60 || a.Failure != "f1" {
		t.Fatalf("api = %+v, want a true positive 15 min ahead", a)
	}
	if a := byTarget["shop/Deployment/web"]; a.Outcome != OutcomeOpen {
		t.Fatalf("web = %+v, want still open at minute 16 (horizon 10 + grace)", a)
	}
	if a := byTarget["shop/Deployment/pay"]; a.Outcome != OutcomeDetected {
		t.Fatalf("pay = %+v, want a detection", a)
	}
	if a := byTarget["n1"]; a.Outcome != OutcomeUnscorable {
		t.Fatalf("unknown mode = %+v, want unscorable", a)
	}
	r.Resolve(failures, min(60))
	for _, a := range store.alerts {
		if a.Target == "shop/Deployment/web" && a.Outcome != OutcomeFalsePositive {
			t.Fatalf("web = %+v, want a false positive after its horizon and grace", a)
		}
	}
	failures = append(failures, journal.Entry{ID: "crash", Type: journal.TypeErrorExit, Workload: "shop/Deployment/pay", Start: min(20)},
		journal.Entry{ID: "loop", Type: journal.TypeCrashLoop, Workload: "shop/Deployment/pay", Start: min(21)})
	s := Summarize(store.list(), failures, min(-60), min(60))
	if s.DetectOnly != 2 || s.PredictableFails != 2 {
		t.Fatalf("summary = %+v, want 2 detect-only (error exit, crash loop) out of the score", s)
	}
	if s.TruePositives != 1 || s.FalsePositives != 1 || s.Missed != 1 || s.Detected != 1 || s.MedianLeadSeconds != 15*60 {
		t.Fatalf("summary = %+v, want 1 TP, 1 FP, 1 missed (the db OOM), 1 detection, lead 15 min", s)
	}
}

func TestLateAlertIsNotATruePositive(t *testing.T) {
	store := &mem{alerts: map[string]Alert{}}
	r := New(store)
	failures := []journal.Entry{{ID: "f", Type: journal.TypeOOMKilled, Workload: "shop/Deployment/api", Start: min(5)}}
	r.Observe([]View{{Level: "workload", Target: "shop/Deployment/api", Workload: "shop/Deployment/api", Mode: "saturation", Kind: KindPredicted, ETASeconds: 600}}, min(6))
	r.Resolve(failures, min(60))
	for _, a := range store.alerts {
		if a.Outcome != OutcomeFalsePositive {
			t.Fatalf("alert after the failure = %+v, want no credit (false positive when no later failure)", a)
		}
	}
	if s := Summarize(store.list(), failures, min(0), min(60)); s.Missed != 1 {
		t.Fatalf("summary = %+v, want the failure missed", s)
	}
}

func TestCardFullMatchesPredictedCard(t *testing.T) {
	store := &mem{alerts: map[string]Alert{}}
	r := New(store)
	r.SetCardModes([]string{"node_filesystem_filling"})
	r.Observe([]View{{Level: "node", Target: "n1//dev/sda1", Mode: "node_filesystem_filling", Kind: KindPredicted, ETASeconds: 3600}}, min(0))
	r.Resolve([]journal.Entry{{ID: "full", Type: "full:node_filesystem_filling", Level: "node", Target: "n1//dev/sda1", Start: min(50)}}, min(51))
	for _, a := range store.alerts {
		if a.Outcome != OutcomeTruePositive || a.LeadSeconds != 50*60 {
			t.Fatalf("alert = %+v, want a true positive 50 min ahead", a)
		}
	}
}

func (m *mem) list() []Alert {
	out := make([]Alert, 0, len(m.alerts))
	for _, a := range m.alerts {
		out = append(out, a)
	}
	return out
}
