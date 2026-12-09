package sim

import (
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

var demoStart = time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)

func TestNewDemoSeedsFourFailures(t *testing.T) {
	d := NewDemo(demoStart)
	tests := []struct {
		workload string
		mode     failuremodes.Mode
		found    bool
		restarts int
	}{
		{"shop/Deployment/checkout", failuremodes.ModeSaturation, true, 0},
		{"ops/Deployment/batch-api", failuremodes.ModeSaturation, true, 0},
		{"shop/Deployment/catalog", failuremodes.ModeCPUThrottling, true, 0},
		{"shop/Deployment/payments", "", false, demoCrashRestarts},
		{"shop/Deployment/frontend", "", false, 0},
	}
	for _, tt := range tests {
		t.Run(tt.workload, func(t *testing.T) {
			est, found := d.Worst(tt.workload, demoStart)
			if found != tt.found || est.Mode != tt.mode {
				t.Fatalf("Worst = %v %v, want %v %v", est.Mode, found, tt.mode, tt.found)
			}
			if got := d.RecentRestarts(tt.workload, demoStart, time.Hour); got != tt.restarts {
				t.Fatalf("RecentRestarts = %d, want %d", got, tt.restarts)
			}
		})
	}
	if n := len(d.Workloads(demoStart)); n != len(demoWorkloads) {
		t.Fatalf("Workloads = %d, want %d", n, len(demoWorkloads))
	}
}

func TestDemoLeakCountsDownThenKillsThenStartsOver(t *testing.T) {
	d := NewDemo(demoStart)
	w := "shop/Deployment/checkout"

	est, _ := d.Worst(w, demoStart.Add(10*time.Minute))
	if est.ETF != 12*time.Minute || est.ETFEarly >= est.ETF || est.ETFLate <= est.ETF {
		t.Fatalf("after 10 min: ETF %v [%v, %v], want 12m inside its range", est.ETF, est.ETFEarly, est.ETFLate)
	}
	if est, _ := d.Worst(w, demoStart.Add(23*time.Minute)); est.Mode != failuremodes.ModeOOMKilled {
		t.Fatalf("after the deadline: %v, want an OOM kill", est.Mode)
	}
	if est, _ := d.Worst(w, demoStart.Add(28*time.Minute)); est.Mode != failuremodes.ModeSaturation || est.ETF != 22*time.Minute {
		t.Fatalf("after the kill pause: %v %v, want a new 22m leak", est.Mode, est.ETF)
	}
}

func TestDemoInject(t *testing.T) {
	d := NewDemo(demoStart)
	if err := d.Inject("lab/Deployment/api", PatternMemoryLeak, demoStart); err != nil {
		t.Fatal(err)
	}
	if est, ok := d.Worst("lab/Deployment/api", demoStart); !ok || est.Mode != failuremodes.ModeSaturation {
		t.Fatalf("injected leak not reported: %v %v", est.Mode, ok)
	}
	if err := d.Inject("api", PatternMemoryLeak, demoStart); err == nil {
		t.Fatal("accepted a workload without namespace and kind")
	}
	if err := d.Inject("lab/Deployment/api", "meteor", demoStart); err == nil {
		t.Fatal("accepted an unknown pattern")
	}
}

func TestDemoMemorySeriesRisesToTheForecastUsage(t *testing.T) {
	tests := []struct {
		name     string
		workload string
		at       time.Duration
		points   int
	}{
		{"leak, 10 min in: readings since the leak started", "shop/Deployment/checkout", 10 * time.Minute, 21},
		{"slow burn, 25 min in: readings since the leak started", "ops/Deployment/batch-api", 25 * time.Minute, 51},
		{"healthy workload: no readings", "shop/Deployment/frontend", 10 * time.Minute, 0},
		{"crash loop: no memory estimate, no readings", "shop/Deployment/payments", 10 * time.Minute, 0},
		{"during the OOM kill pause: no readings", "shop/Deployment/checkout", 23 * time.Minute, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Arrange
			d := NewDemo(demoStart)
			now := demoStart.Add(tt.at)

			// Act
			series := d.memorySeriesAt(tt.workload, now)

			// Assert
			if tt.points == 0 {
				if len(series) != 0 {
					t.Fatalf("got %d pods, want none", len(series))
				}
				return
			}
			if len(series) != 1 || series[0].Pod != podName(tt.workload) || len(series[0].Points) != tt.points {
				t.Fatalf("got %+v, want one pod %s with %d points", series, podName(tt.workload), tt.points)
			}
			pts := series[0].Points
			for i := 1; i < len(pts); i++ {
				if !pts[i].At.After(pts[i-1].At) || pts[i].Usage <= pts[i-1].Usage {
					t.Fatalf("point %d does not rise in time and usage: %+v then %+v", i, pts[i-1], pts[i])
				}
			}
			est, _ := d.Worst(tt.workload, now)
			if last := pts[len(pts)-1]; !last.At.Equal(now) || last.Usage != est.Usage {
				t.Fatalf("last point %+v, want usage %v at now, as the estimate", last, est.Usage)
			}
		})
	}
}

// The API keeps a workload healthy while its forecast is beyond the warning
// horizon (30 min by default), so a longer demo lead would show a healthy
// card with a forecast on it.
func TestDemoLeadsStayWithinTheWarningHorizon(t *testing.T) {
	for _, pattern := range AllPatterns {
		lead, err := patternLead(pattern)
		if err != nil || lead > 30*time.Minute {
			t.Errorf("%s: lead %v, err %v; want at most 30 min", pattern, lead, err)
		}
	}
}
