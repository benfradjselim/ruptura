package api

import (
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/telemetry"
)

// unusualSource is a failure source that also knows an unusual workload.
type unusualSource struct {
	fakeSource
	unusual map[string]failuremodes.Estimate
}

func (u unusualSource) Unusual(w string, _ time.Time) (failuremodes.Estimate, bool) {
	est, ok := u.unusual[w]
	return est, ok
}

func TestFleet_MemoryBeyondUsualIsInformation(t *testing.T) {
	cache := failuremodes.Estimate{Mode: failuremodes.ModeMemoryBeyondUsual, Pod: "shop/cache-1", ETF: 3 * time.Minute, Usage: 0.95,
		Ceiling: 600 * 1024 * 1024, CeilingSource: "7-day P99 + 20%"}
	far := cache
	far.ETF = 48 * time.Hour
	h := New(nil, nil, telemetry.NewRegistry("test"), telemetry.NewHealthChecker(), "key")
	h.SetFailureModes(unusualSource{
		fakeSource: fakeSource{workloads: []string{"shop/Deployment/cache", "shop/Deployment/web"}},
		unusual:    map[string]failuremodes.Estimate{"shop/Deployment/cache": cache, "shop/Deployment/web": far},
	})

	got := fleetOf(t, h)

	if got.HealthyHosts != 2 {
		t.Fatalf("fleet = %+v, want both workloads healthy", got)
	}
	byName := map[string]fleetHost{}
	for _, host := range got.Hosts {
		if host.Failure != nil || host.Risk != 0 || host.ETFSeconds != 0 {
			t.Errorf("%s: %+v, want no failure, risk or deadline", host.Host, host)
		}
		byName[host.Host] = host
	}
	if notice := byName["shop/Deployment/web"].Notice; notice != nil {
		t.Errorf("a level two days away is reported: %+v", notice)
	}
	notice := byName["shop/Deployment/cache"].Notice
	if notice == nil || notice.Mode != "memory_beyond_usual" || notice.Pod != "shop/cache-1" {
		t.Fatalf("notice = %+v", notice)
	}
	text := strings.Join(append(notice.Evidence, notice.Suggestion), " | ")
	for _, want := range []string{"No memory limit set", "600 MiB", "7-day P99 + 20%", "Set a memory limit"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	if len(h.Failures()) != 0 {
		t.Error("an unusual memory level is listed as a failure")
	}
}

func TestReplicasUnavailable_Unschedulable(t *testing.T) {
	est := failuremodes.Estimate{Mode: failuremodes.ModeReplicasUnavailable, Pod: "shop/det-replicas-2", Reason: "FailedScheduling", Usage: 1, Confidence: 1}
	result := failureResult("shop/Deployment/det-replicas", "degraded", &est, false)
	text := strings.Join(append(result.Evidence, result.RecommendedAction), " | ")
	for _, want := range []string{"1 replica unavailable", "FailedScheduling for pod det-replicas-2", "scheduling constraints"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in %q", want, text)
		}
	}
	oom := failuremodes.Estimate{Mode: failuremodes.ModeOOMKilled, Pod: "shop/det-oom-1", Confidence: 1}
	if got := failureResult("shop/Deployment/det-oom", "critical", &oom, true); got.FailureMode != "oom_killed" {
		t.Errorf("crash loop caused by OOM reported as %q", got.FailureMode)
	}
}
