package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

const auditReport = `{
  "schemaVersion": "1.0",
  "id": "initial-20261218-0400",
  "type": "initial",
  "generatedAt": "2026-12-18T04:00:00Z",
  "coverage": {"platform": "openshift", "version": "4.17", "nodes": 3, "prometheus": "https://thanos:9091",
    "retention": "15d", "seen": ["pods"], "notSeen": [{"what": "hidden/api", "reason": "no limits"}],
    "calibratedPercent": 50, "calibration": "half calibrated"},
  "historyDepth": "36h0m0s",
  "firstPage": {"lang": "en", "cluster": "prod", "state": "critical", "reason": "1 failing now, starting with hidden/db", "actions": [{"target": "hidden/db"}]},
  "platform": {"counts": {"W1": 1}, "items": [{"id": "W1", "level": "workload", "target": "openshift-dns/dns"}]},
  "ruptura": {"ongoing": [{"card": "oom", "level": "workload", "target": "ruptura-system/ruptura"}]},
  "countsByScope": {"platform": {"N1": 1}},
  "incidents": {"from": "2026-12-17T04:00:00Z", "to": "2026-12-18T04:00:00Z", "covered": "24h0m0s", "items": [
    {"workload": "shop/api", "level": "workload", "type": "out of memory kill", "count": 3},
    {"workload": "hidden/db", "level": "workload", "type": "container crash", "count": 2},
    {"workload": "worker-1", "level": "node", "type": "node not ready", "count": 1}
  ]},
  "addedLater": "hidden/db",
  "ongoing": [
    {"card": "oom-loop", "level": "workload", "target": "shop/api-1/app", "kind": "detected", "action": "raise",
     "impactProven": true, "evidence": ["Memory at 97% of its limit", "Can hit its callers: billing"],
     "impact": ["shop/web calls it (12.5 calls/min observed)", "hidden/billing calls it (3.0 calls/min observed)",
       "Route shop/web (shop.example.com/a) sends outside traffic to it", "Service hidden/api points to it"]},
    {"card": "oom-loop", "level": "workload", "target": "hidden/db-0/db", "kind": "detected", "action": "raise"}
  ],
  "risks": [
    {"id": "W1", "level": "workload", "target": "shop/Deployment/api", "card": "c", "severity": "warning", "summary": "s", "action": "a",
     "rules": ["W1", "W2"], "exposed": ["shop/web-1", "hidden/db-0"]},
    {"id": "NS1", "level": "namespace", "target": "hidden/quota", "card": "c", "severity": "warning", "summary": "s", "action": "a"},
    {"id": "N1", "level": "node", "target": "worker-1/var", "card": "c", "severity": "critical", "summary": "s", "action": "a"}
  ],
  "findings": [
    {"id": "NS2", "level": "namespace", "target": "shop", "card": "c", "severity": "info", "summary": "s", "action": "a"},
    {"id": "C1", "level": "cluster", "target": "shop/pdb", "card": "c", "severity": "warning", "summary": "s", "action": "a",
     "evidence": [{"query": "poddisruptionbudget status", "value": "0 allowed"}, {"query": "pods of the PDB on nodes", "value": "worker-1, hidden/db-0"}],
     "exposed": ["hidden/db-0"], "drainNode": "worker-1"},
    {"id": "C1", "level": "cluster", "target": "hidden/pdb", "card": "c", "severity": "warning", "summary": "s", "action": "a"},
    {"id": "C2", "level": "cluster", "target": "busiest node worker-1", "card": "c", "severity": "warning", "summary": "s", "action": "a"}
  ],
  "changes": {"previous": "initial-20261217-0400", "new": ["W1|shop/Deployment/api", "W2|shop/Deployment/api", "N1|worker-1/var"],
    "resolved": ["W2|shop/Deployment/web"], "stillOpen": ["NS1|hidden/quota", "oom-loop|shop/api-1/app"], "calibrated": ["N1|worker-1/var"]},
  "outcomes": {"predicted": 2, "missed": 1, "notHappened": 0, "alreadyOngoing": 2, "recurrences": 5, "items": [
    {"key": "container|shop/api", "workload": "shop/api", "result": "predicted", "at": "2026-12-18T03:00:00Z", "leadTime": "40m0s"},
    {"key": "container|shop/web", "workload": "shop/web", "result": "alreadyOngoing", "at": "2026-12-18T03:00:00Z", "recurrences": 2},
    {"key": "disk|shop/var", "workload": "shop/var", "result": "predicted", "at": "2026-12-18T03:00:00Z"},
    {"key": "container|hidden/db", "workload": "hidden/db", "result": "alreadyOngoing", "at": "2026-12-18T03:00:00Z", "recurrences": 3}
  ]}
}`

func decodeAudit(t *testing.T, raw []byte) map[string]interface{} {
	t.Helper()
	var out map[string]interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	return out
}

func targets(v interface{}) []string {
	out := []string{}
	for _, item := range v.([]interface{}) {
		out = append(out, item.(map[string]interface{})["target"].(string))
	}
	return out
}

func TestFilterAudit_ClusterReaderSeesEverything(t *testing.T) {
	checker := &mapChecker{allowed: map[string]bool{allNamespaces: true}}
	out, err := filterAudit([]byte(auditReport), newNamespaceFilter(context.Background(), "t", checker))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAudit(t, out)
	want := decodeAudit(t, []byte(auditReport))
	want["scope"] = scopeCluster
	if !reflect.DeepEqual(got, want) {
		t.Errorf("cluster reader got a changed report:\n%v\nwant\n%v", got, want)
	}
}

func TestFilterAudit_NamespaceUser(t *testing.T) {
	checker := &mapChecker{allowed: map[string]bool{"shop": true}}
	out, err := filterAudit([]byte(auditReport), newNamespaceFilter(context.Background(), "t", checker))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAudit(t, out)

	if got["scope"] != scopeNamespaces {
		t.Errorf("scope = %v, want %s", got["scope"], scopeNamespaces)
	}
	if ts := targets(got["ongoing"]); !reflect.DeepEqual(ts, []string{"shop/api-1/app"}) {
		t.Errorf("ongoing = %v", ts)
	}
	if ts := targets(got["risks"]); !reflect.DeepEqual(ts, []string{"shop/Deployment/api"}) {
		t.Errorf("risks = %v (node risk and hidden namespace must go)", ts)
	}
	if ts := targets(got["findings"]); !reflect.DeepEqual(ts, []string{"shop", "shop/pdb"}) {
		t.Errorf("findings = %v (C1 of a visible namespace stays, other cluster findings go)", ts)
	}
	pdb := got["findings"].([]interface{})[1].(map[string]interface{})
	wantPDB := map[string]interface{}{
		"id": "C1", "level": "cluster", "target": "shop/pdb", "card": "c", "severity": "warning", "summary": "s", "action": "a",
		"evidence": []interface{}{map[string]interface{}{"query": "poddisruptionbudget status", "value": "0 allowed"}},
	}
	if !reflect.DeepEqual(pdb, wantPDB) {
		t.Errorf("C1 = %v, want only its own fields and the PDB status evidence, without exposed pods or node", pdb)
	}
	impact := got["ongoing"].([]interface{})[0].(map[string]interface{})["impact"]
	if !reflect.DeepEqual(impact, []interface{}{
		"shop/web calls it (12.5 calls/min observed)", "Route shop/web (shop.example.com/a) sends outside traffic to it",
	}) {
		t.Errorf("impact = %v", impact)
	}
	evidence := got["ongoing"].([]interface{})[0].(map[string]interface{})["evidence"]
	if !reflect.DeepEqual(evidence, []interface{}{"Memory at 97% of its limit"}) {
		t.Errorf("evidence = %v, want no caller names", evidence)
	}
	exposed := got["risks"].([]interface{})[0].(map[string]interface{})["exposed"]
	if !reflect.DeepEqual(exposed, []interface{}{"shop/web-1"}) {
		t.Errorf("exposed = %v", exposed)
	}

	coverage := got["coverage"].(map[string]interface{})
	for _, hidden := range []string{"prometheus", "retention", "nodes", "notSeen"} {
		if _, ok := coverage[hidden]; ok {
			t.Errorf("coverage keeps %q for a namespace user", hidden)
		}
	}
	if coverage["calibratedPercent"] != float64(50) || coverage["platform"] != "openshift" {
		t.Errorf("coverage = %v", coverage)
	}

	changes := got["changes"].(map[string]interface{})
	wantChanges := map[string]interface{}{
		"previous":   "initial-20261217-0400",
		"new":        []interface{}{"W1|shop/Deployment/api", "W2|shop/Deployment/api"},
		"resolved":   []interface{}{},
		"stillOpen":  []interface{}{"oom-loop|shop/api-1/app"},
		"calibrated": []interface{}{},
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Errorf("changes = %v, want %v", changes, wantChanges)
	}

	outcomes := got["outcomes"].(map[string]interface{})
	wantCounts := map[string]float64{"predicted": 1, "late": 0, "missed": 0, "notHappened": 0, "alreadyOngoing": 1, "recurrences": 2}
	for name, want := range wantCounts {
		if outcomes[name] != want {
			t.Errorf("outcomes %s = %v, want %v", name, outcomes[name], want)
		}
	}
	if n := len(outcomes["items"].([]interface{})); n != 2 {
		t.Errorf("outcomes items = %d, want 2", n)
	}
}

func TestFilterAudit_NamespaceUserGetsNoClusterBlock(t *testing.T) {
	checker := &mapChecker{allowed: map[string]bool{"shop": true}}
	out, err := filterAudit([]byte(auditReport), newNamespaceFilter(context.Background(), "t", checker))
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAudit(t, out)

	for _, hidden := range []string{"firstPage", "platform", "ruptura", "countsByScope", "addedLater"} {
		if _, ok := got[hidden]; ok {
			t.Errorf("namespace user gets %q, computed on the whole cluster", hidden)
		}
	}
	if got["schemaVersion"] != "1.0" || got["historyDepth"] != "36h0m0s" {
		t.Errorf("report header lost: %v", got)
	}
	incidents := got["incidents"].(map[string]interface{})
	if incidents["covered"] != "24h0m0s" {
		t.Errorf("covered = %v", incidents["covered"])
	}
	items := incidents["items"].([]interface{})
	if len(items) != 1 || items[0].(map[string]interface{})["workload"] != "shop/api" {
		t.Errorf("incidents = %v, want only shop/api", items)
	}
}

func TestImpactNamespace(t *testing.T) {
	tests := []struct{ in, want string }{
		{"shop/web calls it (12.5 calls/min observed)", "shop"},
		{"shop/web is configured to call it (env API_URL)", "shop"},
		{"Ingress shop/web (host/path) sends outside traffic to it", "shop"},
		{"Service shop/api points to it", "shop"},
		{"something else entirely", ""},
		{"called from hidden/db", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := impactNamespace(tt.in); got != tt.want {
			t.Errorf("impactNamespace(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFilterAudit_Errors(t *testing.T) {
	if _, err := filterAudit([]byte(`[`), newNamespaceFilter(context.Background(), "t", &mapChecker{})); err == nil {
		t.Error("broken JSON accepted")
	}
	boom := errors.New("api server down")
	_, err := filterAudit([]byte(auditReport), newNamespaceFilter(context.Background(), "t", &mapChecker{err: boom}))
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the checker error", err)
	}
}

func TestFirstSegment(t *testing.T) {
	tests := []struct{ in, want string }{
		{"shop/Deployment/api", "shop"},
		{"shop/web-1", "shop"},
		{"shop", "shop"},
		{"/x", ""},
		{"", ""},
	}
	for _, tt := range tests {
		if got := firstSegment(tt.in); got != tt.want {
			t.Errorf("firstSegment(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestFilterAudit_NoReportAtThisScope(t *testing.T) {
	const answer = `{"scope":"workload","message":"No audit report at workload scope. Set scope to namespace, node or cluster."}`
	for _, allowed := range []map[string]bool{{allNamespaces: true}, {"shop": true}, {}} {
		out, err := filterAudit([]byte(answer), newNamespaceFilter(context.Background(), "t", &mapChecker{allowed: allowed}))
		if err != nil || string(out) != answer {
			t.Errorf("allowed %v: got %s, %v", allowed, out, err)
		}
	}
}

func TestFilterAudit_NamespaceUserSeesTheScopeNotItsCount(t *testing.T) {
	const report = `{"coverage":{"scope":"namespace","scopeCount":3,"outsideScope":["nodes"],"nodes":4}}`
	out, err := filterAudit([]byte(report), newNamespaceFilter(context.Background(), "t", &mapChecker{allowed: map[string]bool{"shop": true}}))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"scope": "namespace", "outsideScope": []interface{}{"nodes"}}
	if got := decodeAudit(t, out)["coverage"]; !reflect.DeepEqual(got, want) {
		t.Errorf("coverage = %v, want %v", got, want)
	}
}
