// Package families finds which signal families a cluster has, from the metric
// names its Prometheus holds, against a registry kept as catalog data: GPU
// (DCGM), VMware (vSphere CSI), each CNI, the service graph, and so on. A card
// that needs a metric of a family the cluster lacks is skipped, not queried.
package families

import (
	"regexp"
	"sort"
	"strings"

	"github.com/benfradjselim/ruptura/internal/sources"
)

// Status is one family and whether the cluster has it.
type Status struct {
	Name    string `json:"name"`
	Present bool   `json:"present"`
	Metrics int    `json:"metrics"` // metric names of the family found
}

// Inventory is the families of a cluster at one discovery.
type Inventory struct {
	Families []Status `json:"families"`
	names    map[string]bool
	registry []sources.Family
}

// identifier finds words that may be metric names in a PromQL query.
var identifier = regexp.MustCompile(`[A-Za-z_:][A-Za-z0-9_:]*`)

// Discover matches metric names against the registry.
func Discover(registry []sources.Family, names []string) Inventory {
	inv := Inventory{names: make(map[string]bool, len(names)), registry: registry}
	for _, n := range names {
		inv.names[n] = true
	}
	for _, f := range registry {
		st := Status{Name: f.Name}
		for _, n := range names {
			if f.Matches(n) {
				st.Metrics++
			}
		}
		st.Present = st.Metrics > 0
		inv.Families = append(inv.Families, st)
	}
	sort.Slice(inv.Families, func(i, j int) bool { return inv.Families[i].Name < inv.Families[j].Name })
	return inv
}

// Known reports whether the inventory was read from Prometheus.
func (inv Inventory) Known() bool { return len(inv.names) > 0 }

// Present reports whether the cluster has the named family.
func (inv Inventory) Present(family string) bool {
	for _, f := range inv.Families {
		if f.Name == family {
			return f.Present
		}
	}
	return false
}

// Missing returns the metric names a query uses that belong to a registered
// family and that the cluster does not have. An inventory that was never read
// misses nothing, so cards still run when discovery fails.
func (inv Inventory) Missing(query string) []string {
	if !inv.Known() {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	for _, word := range identifier.FindAllString(stripStrings(query), -1) {
		if seen[word] || inv.names[word] || !inv.registered(word) {
			continue
		}
		seen[word] = true
		out = append(out, word)
	}
	return out
}

func (inv Inventory) registered(name string) bool {
	for _, f := range inv.registry {
		if f.Matches(name) {
			return true
		}
	}
	return false
}

// stripStrings removes quoted label values, so a value that looks like a
// metric name is not taken for one.
func stripStrings(q string) string {
	var b strings.Builder
	in := false
	for _, r := range q {
		if r == '"' {
			in = !in
			continue
		}
		if !in {
			b.WriteRune(r)
		}
	}
	return b.String()
}
