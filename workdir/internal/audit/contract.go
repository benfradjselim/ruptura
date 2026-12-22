package audit

import (
	"slices"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// scopeOf says who can act on an entry.
func scopeOf(level, target string) string {
	if ns := namespaceOf(level, target); ns == "" || isPlatform(ns) {
		return ScopePlatform
	}
	return ScopeTenant
}

// withScope sets the scope of every entry and counts risks and findings by it.
func withScope(r Report) Report {
	out := r
	scoped := func(k Risk) Risk { k.Scope = scopeOf(k.Level, k.Target); return k }
	out.Risks, out.Findings = mapped(r.Risks, scoped), mapped(r.Findings, scoped)
	out.Ongoing = mapped(r.Ongoing, func(o Ongoing) Ongoing { o.Scope = scopeOf(o.Level, o.Target); return o })
	out.Incidents.Items = mapped(r.Incidents.Items, func(i Incident) Incident { i.Scope = scopeOf(i.Level, i.Workload); return i })
	out.CountsByScope = map[string]map[string]int{ScopePlatform: {}, ScopeTenant: {}}
	for _, k := range slices.Concat(out.Risks, out.Findings) {
		out.CountsByScope[k.Scope][k.ID]++
	}
	return out
}

// covered is the longest time the samples of one series cover.
func (s Series) covered() time.Duration {
	var longest time.Duration
	for _, class := range []map[string][]failuremodes.Sample{s.ContainerMem, s.NodeMemBytes, s.Requests, s.DiskUsed, s.VolumeUsed, s.QuotaUsed} {
		for _, samples := range class {
			longest = max(longest, span(samples))
		}
	}
	return longest
}

// mapped applies f to each item, into a new list.
func mapped[T, U any](in []T, f func(T) U) []U {
	out := make([]U, len(in))
	for i, item := range in {
		out[i] = f(item)
	}
	return out
}
