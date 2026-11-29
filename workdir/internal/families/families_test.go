package families

import (
	"testing"

	"github.com/benfradjselim/ruptura/internal/sources"
)

func registry() []sources.Family {
	return []sources.Family{
		{Name: "kube-state-metrics", Prefixes: []string{"kube_"}},
		{Name: "node-exporter", Prefixes: []string{"node_"}},
		{Name: "gpu-dcgm", Prefixes: []string{"DCGM_FI_"}},
		{Name: "cilium", Prefixes: []string{"cilium_"}},
	}
}

// The wiring test: a known list of metric names gives exactly the known
// families present and absent, and the known card decisions.
func TestDiscover(t *testing.T) {
	inv := Discover(registry(), []string{"kube_pod_info", "kube_node_status_condition", "node_load1", "up"})
	if !inv.Present("kube-state-metrics") || !inv.Present("node-exporter") || inv.Present("gpu-dcgm") || inv.Present("cilium") {
		t.Fatalf("families = %+v", inv.Families)
	}
	if got := inv.Missing(`max by (node) (kube_node_status_condition{condition="Ready"})`); len(got) != 0 {
		t.Fatalf("present metric reported missing: %v", got)
	}
	if got := inv.Missing(`max by (instance) (rate(cilium_drop_count_total{reason="Policy denied"}[5m])) > bool 0`); len(got) != 1 || got[0] != "cilium_drop_count_total" {
		t.Fatalf("missing = %v, want the absent cilium metric", got)
	}
	// A name of a known family that the cluster lacks makes the query missing;
	// functions, labels and unknown words are ignored.
	if got := inv.Missing(`sum by (namespace,pod) (kube_pod_absent_metric) and on(pod) up`); len(got) != 1 || got[0] != "kube_pod_absent_metric" {
		t.Fatalf("missing = %v", got)
	}
}

func TestDiscoverWithoutNames(t *testing.T) {
	inv := Discover(registry(), nil)
	for _, f := range inv.Families {
		if f.Present {
			t.Fatalf("family %s present with no metric names", f.Name)
		}
	}
	if inv.Known() {
		t.Fatal("inventory with no names claims to be known")
	}
	if got := inv.Missing("kube_pod_info"); len(got) != 0 {
		t.Fatalf("an unknown inventory must not skip cards: %v", got)
	}
}
