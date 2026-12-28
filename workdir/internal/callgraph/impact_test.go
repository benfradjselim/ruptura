package callgraph

import (
	"slices"
	"testing"
)

func TestImpactsNameOnlyDirectAndProvenUses(t *testing.T) {
	label := func(app string) map[string]string { return map[string]string{"app": app} }
	workloads := []Workload{
		{Namespace: "shop", Kind: "Deployment", Name: "web", Labels: label("web"), Env: []EnvVar{{Name: "API_URL", Value: "http://api:8080"}}},
		{Namespace: "shop", Kind: "Deployment", Name: "api", Labels: label("api")},
		{Namespace: "shop", Kind: "StatefulSet", Name: "db", Labels: label("db")},
		{Namespace: "shop", Kind: "Deployment", Name: "cache", Labels: label("cache")},
		{Namespace: "shop", Kind: "Deployment", Name: "worker", Labels: label("worker")},
	}
	var services []Service
	for _, name := range []string{"web", "api", "db", "cache"} {
		services = append(services, Service{Namespace: "shop", Name: name, Selector: label(name)})
	}
	entries := []Entry{{Kind: "Route", Namespace: "shop", Name: "front", Host: "shop.example.com", Service: "web"}}
	observed := []Observed{{ClientNamespace: "shop", Client: "api", ServerNamespace: "shop", Server: "db", PerMinute: 12.4}}

	got := Build(workloads, services, entries, observed).Impacts()

	want := map[string][]string{
		"shop/Deployment/web":   {"Route shop/front (shop.example.com) sends outside traffic to it"},
		"shop/Deployment/api":   {"shop/web is configured to call it (API_URL)"},
		"shop/StatefulSet/db":   {"shop/api calls it (12.4 calls/min observed)"},
		"shop/Deployment/cache": {"Service shop/cache points to it"},
	}
	if len(got) != len(want) {
		t.Fatalf("impacts = %v", got)
	}
	for id, texts := range want {
		if !slices.Equal(got[id], texts) {
			t.Errorf("%s: %v, want %v", id, got[id], texts)
		}
	}
}

func TestImpactsPutObservedCallsFirstAndSayOneCallerOnce(t *testing.T) {
	workloads := []Workload{
		{Namespace: "shop", Kind: "Deployment", Name: "web", Labels: map[string]string{"app": "web"}, Env: []EnvVar{{Name: "API_URL", Value: "http://api:8080"}}},
		{Namespace: "shop", Kind: "Deployment", Name: "api", Labels: map[string]string{"app": "api"}},
	}
	services := []Service{{Namespace: "shop", Name: "api", Selector: map[string]string{"app": "api"}}}
	observed := []Observed{{ClientNamespace: "shop", Client: "web", ServerNamespace: "shop", Server: "api", PerMinute: 3}}

	got := Build(workloads, services, nil, observed).Impacts()["shop/Deployment/api"]

	if !slices.Equal(got, []string{"shop/web calls it (3.0 calls/min observed)"}) {
		t.Fatalf("impact = %v", got)
	}
}
