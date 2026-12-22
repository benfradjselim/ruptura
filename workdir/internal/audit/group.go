package audit

import (
	"slices"
	"sort"
	"strings"
)

// riskRank says which risk speaks for a workload: the live forecast of the
// engine first, then the trend of its own memory, the peak against the limit,
// and last the trend of its node.
var riskRank = map[string]int{liveID: 0, "W3": 1, "W2": 2, "W1": 3}

// groupRisks leaves one risk per workload, with one deadline. The others
// become evidence. Risks of nodes, namespaces and the cluster are not changed.
func groupRisks(in []Risk) []Risk {
	groups, order := groupBy(in, func(r Risk) string { return workloadKey(r.Level, r.Workload) })
	out := make([]Risk, 0, len(order))
	for _, key := range order {
		if key == "" {
			out = append(out, groups[key]...)
			continue
		}
		out = append(out, mergeRisks(groups[key]))
	}
	return out
}

func mergeRisks(in []Risk) Risk {
	ranked := append([]Risk(nil), in...)
	sort.SliceStable(ranked, func(i, j int) bool { return speaksBefore(ranked[i], ranked[j]) })
	main := ranked[0]
	main.Target, main.Rules, main.Objects = main.Workload, nil, nil
	main.Evidence = append([]Evidence(nil), main.Evidence...)
	for i, r := range ranked {
		main.Rules = appendNew(main.Rules, r.ID)
		main.Objects = appendNew(main.Objects, r.Target)
		main.Exposed = appendNew(main.Exposed, r.Exposed...)
		if i > 0 {
			main.Evidence = append(main.Evidence, asEvidence(r))
		}
	}
	return main
}

// speaksBefore puts a risk with a date before one without, then follows
// riskRank, then the earliest deadline.
func speaksBefore(a, b Risk) bool {
	if (a.Deadline != nil) != (b.Deadline != nil) {
		return a.Deadline != nil
	}
	if riskRank[a.ID] != riskRank[b.ID] {
		return riskRank[a.ID] < riskRank[b.ID]
	}
	return a.Deadline != nil && a.Deadline.Before(*b.Deadline)
}

// asEvidence is what a risk brings to the one that speaks for its workload. Its
// own deadline is left out.
func asEvidence(r Risk) Evidence {
	out := Evidence{Value: r.Target + ": " + r.Summary}
	var values []string
	for _, e := range r.Evidence {
		if out.Query == "" {
			out.Query = e.Query
		}
		if e.Value != "" {
			values = append(values, e.Value)
		}
	}
	if len(values) > 0 {
		out.Value += " (" + strings.Join(values, "; ") + ")"
	}
	return out
}

// groupOngoing leaves one failure per workload: OOM kills first, then crashes,
// then the rest, detected ones before forecasts.
func groupOngoing(in []Ongoing) []Ongoing {
	groups, order := groupBy(in, func(o Ongoing) string { return workloadKey(o.Level, o.Workload) })
	out := make([]Ongoing, 0, len(order))
	for _, key := range order {
		if key == "" {
			out = append(out, groups[key]...)
			continue
		}
		out = append(out, mergeOngoing(groups[key]))
	}
	return out
}

func mergeOngoing(in []Ongoing) Ongoing {
	ranked := append([]Ongoing(nil), in...)
	sort.SliceStable(ranked, func(i, j int) bool { return ongoingRank(ranked[i]) < ongoingRank(ranked[j]) })
	main := ranked[0]
	main.Target = main.Workload
	main.Cards, main.Objects, main.Evidence, main.Impact = nil, nil, nil, nil
	for _, o := range ranked {
		main.Cards = appendNew(main.Cards, o.Card)
		main.Objects = appendNew(main.Objects, o.Target)
		main.Evidence = appendNew(main.Evidence, o.Evidence...)
		main.Impact = appendNew(main.Impact, o.Impact...)
		main.Forgotten = main.Forgotten || o.Forgotten
	}
	return main
}

func ongoingRank(o Ongoing) int {
	switch {
	case o.Kind == "predicted":
		return 3
	case isMemoryCard(o.Card):
		return 0
	case familyOfFailure(o) == familyContainer:
		return 1
	}
	return 2
}

// workloadKey is the workload to group by, empty for what is not one.
func workloadKey(level, workload string) string {
	if level != LevelWorkload {
		return ""
	}
	return workload
}

// groupBy splits items by key, with the keys in the order they come.
func groupBy[T any](in []T, key func(T) string) (map[string][]T, []string) {
	groups := map[string][]T{}
	var order []string
	for _, item := range in {
		k := key(item)
		if _, known := groups[k]; !known {
			order = append(order, k)
		}
		groups[k] = append(groups[k], item)
	}
	return groups, order
}

// appendNew appends the values not yet in list, to a new list.
func appendNew(list []string, values ...string) []string {
	out := slices.Clone(list)
	for _, v := range values {
		if !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}
