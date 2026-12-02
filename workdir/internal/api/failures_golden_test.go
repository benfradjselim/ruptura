package api

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// The golden file holds the API items main produces for fixed tracker states.
// UPDATE_GOLDEN=1 rewrites it; that is done once, on main's code, before any
// change (W5 of docs/engine/PREREG-API-FORECAST.md, internal).
const failuresGolden = "testdata/failures_golden.json"

var goldenNow = time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)

const goldenLimit = 256 * 1024 * 1024

// leak feeds a memory leak rising from 40 % to 80 % of the limit over 20 min.
func leak(tr *failuremodes.Tracker, workload, pod string) {
	for i := 0; i <= 40; i++ {
		at := goldenNow.Add(time.Duration(i-40) * 30 * time.Second)
		usage := goldenLimit * (0.4 + 0.4*float64(i)/40)
		tr.Observe(workload, pod, at, usage, goldenLimit, 0)
	}
}

// oomLoop feeds an OOM kill about every 8 min, 7 times.
func oomLoop(tr *failuremodes.Tracker, workload, pod string) {
	for i := 1; i <= 7; i++ {
		at := goldenNow.Add(time.Duration(i-7) * 8 * time.Minute)
		tr.ObserveRestarts(workload, pod, at, i)
		tr.ObserveOOM(workload, pod, true, at)
	}
}

// goldenCases are the tracker states of W2 and W5: none, detection only,
// forecast only, both, and several workloads at once.
func goldenCases() map[string]*failuremodes.Tracker {
	cases := map[string]*failuremodes.Tracker{}

	none := failuremodes.NewTracker()
	for i := 0; i <= 40; i++ {
		none.Observe("fab/Deployment/flat", "fab/flat-1", goldenNow.Add(time.Duration(i-40)*30*time.Second), goldenLimit/2, goldenLimit, 0)
	}
	cases["none"] = none

	detected := failuremodes.NewTracker()
	detected.ObserveRestarts("fab/Deployment/oom", "fab/oom-1", goldenNow.Add(-2*time.Minute), 1)
	detected.ObserveRestarts("fab/Deployment/oom", "fab/oom-1", goldenNow.Add(-time.Minute), 2)
	detected.ObserveOOM("fab/Deployment/oom", "fab/oom-1", true, goldenNow.Add(-time.Minute))
	cases["detection only"] = detected

	forecast := failuremodes.NewTracker()
	leak(forecast, "fab/Deployment/leak", "fab/leak-1")
	cases["forecast only"] = forecast

	both := failuremodes.NewTracker()
	leak(both, "fab/Deployment/leak", "fab/leak-1")
	both.ObserveEvent("fab/Deployment/leak", "fab/leak-1", "BackOff", "Back-off restarting failed container", goldenNow.Add(-time.Minute))
	cases["both"] = both

	several := failuremodes.NewTracker()
	leak(several, "fab/Deployment/leak", "fab/leak-1")
	oomLoop(several, "fab/Deployment/loop", "fab/loop-1")
	cases["several workloads"] = several
	return cases
}

// goldenItems builds the API items of a tracker the way the fleet view does,
// with a fixed clock.
func goldenItems(tr *failuremodes.Tracker) []*FailureResult {
	workloads := tr.Workloads(goldenNow)
	sort.Strings(workloads)
	items := []*FailureResult{}
	for _, w := range workloads {
		var estimate *failuremodes.Estimate
		if est, ok := tr.Worst(w, goldenNow); ok {
			estimate = reportedEstimate(est, riskHorizon)
		}
		crashLoop := tr.RecentRestarts(w, goldenNow, restartWindow) >= recentCrashLoopRestarts || tr.CrashBackOff(w, goldenNow)
		if item := failureResult(w, "critical", estimate, crashLoop); item != nil {
			items = append(items, item)
		}
	}
	return items
}

func goldenBody(t *testing.T) []byte {
	t.Helper()
	out := map[string][]*FailureResult{}
	for name, tr := range goldenCases() {
		out[name] = goldenItems(tr)
	}
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(body, '\n')
}

// W5: for the same tracker states, the API items are byte-identical to those
// main produced when the golden file was written.
func TestFailuresGolden(t *testing.T) {
	body := goldenBody(t)
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(failuresGolden), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(failuresGolden, body, 0o644); err != nil {
			t.Fatal(err)
		}
		t.Logf("golden file written: %s", failuresGolden)
		return
	}
	want, err := os.ReadFile(failuresGolden)
	if err != nil {
		t.Fatalf("golden file missing: %v", err)
	}
	if !bytes.Equal(body, want) {
		t.Fatalf("API items differ from main's golden file:\n--- want\n%s\n--- got\n%s", want, body)
	}
}
