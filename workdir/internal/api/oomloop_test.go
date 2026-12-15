package api

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// W5: an oom_loop result carries the structured answer the pre-registered
// judge reads, no ETA, and is not masked by the crash-loop override.
func TestOOMLoopItem(t *testing.T) {
	const mib = 1024 * 1024
	for _, tc := range []struct {
		name    string
		loop    failuremodes.OOMLoop
		verdict string
		limit   int64
		action  string
	}{
		{"undersized", failuremodes.OOMLoop{Verdict: failuremodes.VerdictUndersized, Plateau: 172 * mib, RecommendedLimit: 224 * mib, Limit: 128 * mib, Kills: 3},
			failuremodes.VerdictUndersized, 224 * mib, "Set the memory limit to 224 MiB"},
		{"leak", failuremodes.OOMLoop{Verdict: failuremodes.VerdictLeak, Limit: 128 * mib, Kills: 3, Rate: 8 * mib / 60.0},
			failuremodes.VerdictLeak, 0, "Fix the memory leak"},
	} {
		est := failuremodes.Estimate{Mode: failuremodes.ModeOOMLoop, Loop: tc.loop, Confidence: 1}
		// crashLoop true: 3 restarts in 30 min, as an OOM loop always has.
		item := failureResult("shop/Deployment/api", "critical", &est, true)
		if item == nil || item.FailureMode != string(failuremodes.ModeOOMLoop) || item.Kind != failureKindDetected {
			t.Fatalf("%s: item = %+v", tc.name, item)
		}
		if item.ETASeconds != 0 || item.OOMLoop == nil || item.OOMLoop.Verdict != tc.verdict || item.OOMLoop.RecommendedLimitBytes != tc.limit {
			t.Fatalf("%s: item = %+v, oomLoop %+v", tc.name, item, item.OOMLoop)
		}
		if !strings.HasPrefix(item.RecommendedAction, tc.action) || len(item.Evidence) != 2 {
			t.Fatalf("%s: action %q, evidence %v", tc.name, item.RecommendedAction, item.Evidence)
		}
		body, _ := json.Marshal(item)
		if !strings.Contains(string(body), `"oomLoop":{"verdict":"`+tc.verdict+`"`) || strings.Contains(string(body), "etaSeconds") {
			t.Fatalf("%s: JSON %s", tc.name, body)
		}
	}
	// An OOM kill alone keeps no oomLoop field.
	plain := failureResult("shop/Deployment/api", "critical", &failuremodes.Estimate{Mode: failuremodes.ModeOOMKilled}, true)
	if plain.OOMLoop != nil {
		t.Fatalf("oom_killed item has an oomLoop: %+v", plain.OOMLoop)
	}
}
