package main

import (
	"context"
	"testing"

	"github.com/benfradjselim/ruptura/internal/callgraph"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/internal/sources"
)

type names []string

func (n names) MetricNames(context.Context) ([]string, error) { return n, nil }

// The wiring test of family discovery with the real catalog: on a cluster
// without Cilium, the Cilium card is skipped and the others stay.
func TestActiveCardsSkipAbsentFamilies(t *testing.T) {
	catalog, err := sources.LoadCatalog()
	if err != nil {
		t.Fatal(err)
	}
	state := &familyState{}
	if got := activeCards(catalog.Cards, state); len(got) != len(catalog.Cards) {
		t.Fatalf("before discovery %d of %d cards active, want all", len(got), len(catalog.Cards))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	discoverFamilies(ctx, names{"kube_horizontalpodautoscaler_status_current_replicas", "kube_horizontalpodautoscaler_spec_max_replicas"}, catalog.Families, state)
	active := activeCards(catalog.Cards, state)
	ids := map[string]bool{}
	for _, c := range active {
		ids[c.ID] = true
	}
	if !ids["hpa-maxed-out"] || ids["network-policy-drops-cilium"] || ids["node-filesystem-filling"] {
		t.Fatalf("active cards = %v", ids)
	}
	inv, skipped := state.Snapshot()
	if !inv.Present("kube-state-metrics") || inv.Present("cilium") || len(skipped) == 0 {
		t.Fatalf("inventory %+v skipped %v", inv.Families, skipped)
	}
}

func TestServiceNames(t *testing.T) {
	graph := func() callgraph.Graph {
		return callgraph.Graph{Entries: []callgraph.Entry{{Kind: "Deployment", Namespace: "shop", Name: "web", Service: "storefront"}}}
	}
	got := serviceNames(graph)("shop/Deployment/web")
	if len(got) != 2 || got[0] != "web" || got[1] != "storefront" {
		t.Fatalf("names = %v, want the workload name then its entry service", got)
	}
	if serviceNames(graph)("bad") != nil {
		t.Fatal("names for a malformed workload key")
	}
}

func TestAlertCategory(t *testing.T) {
	for outcome, want := range map[string]string{outcomes.OutcomeOpen: snapshot.CategoryScored, outcomes.OutcomeDetected: snapshot.CategoryDetectOnly, outcomes.OutcomeUnscorable: snapshot.CategoryUnscorable} {
		if got := alertCategory(outcomes.Alert{Outcome: outcome}); got != want {
			t.Errorf("category(%s) = %s, want %s", outcome, got, want)
		}
	}
}
