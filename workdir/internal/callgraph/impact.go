package callgraph

import (
	"fmt"
	"slices"
	"strings"
)

// impactOrder ranks what shows that a workload is used: outside traffic, calls
// seen, then calls declared.
var impactOrder = []string{SourceRoute, SourceIngress, SourceTraces, SourceEnv}

// Impacts says, for each workload something uses, who a failure of it hits.
// Only direct uses are named. A Service is named when nothing else is known: it
// exposes the workload, but proves no use. A workload that is not in the map has
// neither.
func (g Graph) Impacts() map[string][]string {
	out := map[string][]string{}
	said := map[string]bool{}
	for _, source := range impactOrder {
		for _, e := range g.Edges {
			if e.Source != source || said[e.From+"|"+e.To] {
				continue
			}
			said[e.From+"|"+e.To] = true
			out[e.To] = append(out[e.To], useText(e))
		}
	}
	for id, services := range g.services {
		if len(out[id]) > 0 {
			continue
		}
		for _, name := range services {
			out[id] = append(out[id], "Service "+name+" points to it")
		}
	}
	return out
}

func useText(e Edge) string {
	parts := strings.SplitN(e.From, "/", 3)
	if len(parts) != 3 {
		return e.From
	}
	name := parts[0] + "/" + parts[2]
	switch e.Source {
	case SourceTraces:
		return fmt.Sprintf("%s calls it (%.1f calls/min observed)", name, e.CallsPerMinute)
	case SourceEnv:
		return fmt.Sprintf("%s is configured to call it (%s)", name, e.Via)
	}
	host := ""
	if e.Via != "" {
		host = " (" + e.Via + ")"
	}
	return parts[1] + " " + name + host + " sends outside traffic to it"
}

// servicesOf turns the workloads behind each Service into the Services in
// front of each workload.
func servicesOf(backends map[string][]string) map[string][]string {
	out := map[string][]string{}
	for service, ids := range backends {
		for _, id := range ids {
			out[id] = append(out[id], service)
		}
	}
	for id := range out {
		slices.Sort(out[id])
	}
	return out
}
