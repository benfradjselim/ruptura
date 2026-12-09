package sim

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

const (
	// demoKillPause is how long a demo workload reports its OOM kill before
	// its memory leak starts over.
	demoKillPause = 5 * time.Minute
	// demoCrashRestarts is the restart count a crash looping demo workload
	// reports, enough for the API to call it a crash loop.
	demoCrashRestarts = 6
	// demoSeriesWindow and demoSeriesStep shape the memory readings a demo
	// leak shows: the last 30 minutes, one reading every 30 seconds.
	demoSeriesWindow = 30 * time.Minute
	demoSeriesStep   = 30 * time.Second
)

// demoWorkloads are the workloads demo mode shows, as namespace/Kind/name.
var demoWorkloads = []string{
	"shop/Deployment/frontend", "shop/Deployment/checkout", "shop/Deployment/payments",
	"shop/Deployment/cart", "shop/Deployment/catalog",
	"data/StatefulSet/postgres", "data/StatefulSet/redis", "data/Deployment/kafka-connect",
	"ops/DaemonSet/node-agent", "ops/Deployment/batch-api", "ops/Deployment/ingress", "ops/Deployment/auth",
}

// demoFailure is one synthetic failure. A leak counts down to its deadline,
// is reported as an OOM kill for demoKillPause, then starts over.
type demoFailure struct {
	pattern  string
	lead     time.Duration
	deadline time.Time
}

// Demo is a synthetic failure source for running Ruptura without a cluster.
// It is safe for concurrent use.
type Demo struct {
	mu       sync.Mutex
	failures map[string]*demoFailure
}

// NewDemo returns a demo source seeded with four live failures.
func NewDemo(now time.Time) *Demo {
	d := &Demo{failures: map[string]*demoFailure{}}
	seeds := map[string]string{
		"shop/Deployment/checkout": PatternMemoryLeak,
		"shop/Deployment/payments": PatternCascadeFailure,
		"shop/Deployment/catalog":  PatternTrafficSurge,
		"ops/Deployment/batch-api": PatternSlowBurn,
	}
	for workload, pattern := range seeds {
		_ = d.Inject(workload, pattern, now)
	}
	return d
}

// patternLead is how far ahead a predicted pattern starts.
func patternLead(pattern string) (time.Duration, error) {
	switch pattern {
	case PatternMemoryLeak:
		return 22 * time.Minute, nil
	case PatternSlowBurn:
		// At most the API's default warning horizon: a forecast beyond it
		// leaves the workload healthy, and a healthy card with a forecast
		// on it reads as a contradiction.
		return 30 * time.Minute, nil
	case PatternCascadeFailure, PatternTrafficSurge:
		return 0, nil
	}
	return 0, fmt.Errorf("unknown pattern %q, valid: %v", pattern, AllPatterns)
}

// Inject adds or replaces the synthetic failure of a workload.
func (d *Demo) Inject(workload, pattern string, now time.Time) error {
	if strings.Count(workload, "/") != 2 {
		return fmt.Errorf("workload %q must be namespace/Kind/name", workload)
	}
	lead, err := patternLead(pattern)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.failures[workload] = &demoFailure{pattern: pattern, lead: lead, deadline: now.Add(lead)}
	return nil
}

// Workloads returns the demo workloads and every injected one, sorted.
func (d *Demo) Workloads(time.Time) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	seen := map[string]bool{}
	for _, w := range demoWorkloads {
		seen[w] = true
	}
	for w := range d.failures {
		seen[w] = true
	}
	out := make([]string, 0, len(seen))
	for w := range seen {
		out = append(out, w)
	}
	sort.Strings(out)
	return out
}

// Worst returns the synthetic failure of a workload at now.
func (d *Demo) Worst(workload string, now time.Time) (failuremodes.Estimate, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.failures[workload]
	if !ok {
		return failuremodes.Estimate{}, false
	}
	switch f.pattern {
	case PatternTrafficSurge:
		return failuremodes.Estimate{Mode: failuremodes.ModeCPUThrottling, Confidence: 1, Usage: 0.62}, true
	case PatternCascadeFailure:
		return failuremodes.Estimate{}, false
	}
	left := f.deadline.Sub(now)
	if left <= 0 {
		if -left < demoKillPause {
			return failuremodes.Estimate{Mode: failuremodes.ModeOOMKilled, Confidence: 1, Reason: "OOMKilled"}, true
		}
		f.deadline = now.Add(f.lead)
		left = f.lead
	}
	band := left / 8
	usage := demoUsage(left, f.lead)
	return failuremodes.Estimate{
		Mode: failuremodes.ModeSaturation, Pod: podName(workload),
		ETF: left, ETFEarly: left - band, ETFLate: left + band,
		Confidence: 0.9, Usage: usage,
	}, true
}

// demoUsage is a demo leak's memory, as a share of its limit, with left to
// go before its OOM kill: it climbs in a straight line to the limit.
func demoUsage(left, lead time.Duration) float64 {
	return 1 - left.Minutes()/(lead.Minutes()*1.6)
}

// MemorySeries returns the memory readings behind a demo leak's forecast, so
// the dashboard can draw the curve that rises to the limit.
func (d *Demo) MemorySeries(workload string) []failuremodes.PodSeries {
	return d.memorySeriesAt(workload, time.Now())
}

// memorySeriesAt is MemorySeries at now: one reading every demoSeriesStep,
// ending at now, over the last demoSeriesWindow of the current leak. Only
// memory leaks have readings, and none while the OOM kill is reported.
func (d *Demo) memorySeriesAt(workload string, now time.Time) []failuremodes.PodSeries {
	d.mu.Lock()
	defer d.mu.Unlock()
	f, ok := d.failures[workload]
	if !ok || (f.pattern != PatternMemoryLeak && f.pattern != PatternSlowBurn) || !f.deadline.After(now) {
		return nil
	}
	from := f.deadline.Add(-f.lead)
	if earliest := now.Add(-demoSeriesWindow); from.Before(earliest) {
		from = earliest
	}
	var points []failuremodes.SeriesPoint
	for at := now; !at.Before(from); at = at.Add(-demoSeriesStep) {
		points = append(points, failuremodes.SeriesPoint{At: at, Usage: demoUsage(f.deadline.Sub(at), f.lead)})
	}
	for i, j := 0, len(points)-1; i < j; i, j = i+1, j-1 {
		points[i], points[j] = points[j], points[i]
	}
	return []failuremodes.PodSeries{{Pod: podName(workload), Points: points}}
}

// RecentRestarts reports restarts for crash looping demo workloads.
func (d *Demo) RecentRestarts(workload string, _ time.Time, _ time.Duration) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	if f, ok := d.failures[workload]; ok && f.pattern == PatternCascadeFailure {
		return demoCrashRestarts
	}
	return 0
}

// podName makes a pod name for a demo workload.
func podName(workload string) string {
	name := workload[strings.LastIndex(workload, "/")+1:]
	return workload[:strings.Index(workload, "/")] + "/" + name + "-7d9f8-x2k4q"
}
