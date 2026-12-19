package main

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

const auditReport = `{
  "id": "initial-20261218-0400",
  "type": "initial",
  "generatedAt": "2026-12-18T04:00:00Z",
  "coverage": {"platform": "openshift", "version": "4.17", "nodes": 3, "prometheus": "https://thanos:9091",
    "retention": "15d", "seen": ["pods"], "notSeen": [{"what": "hidden/api", "reason": "no limits"}],
    "calibratedPercent": 50, "calibration": "half calibrated"},
  "historyDepth": "36h0m0s",
  "ongoing": [
    {"card": "oom-loop", "level": "workload", "target": "shop/api-1/app", "kind": "detected", "action": "raise",
     "impact": ["shop/Deployment/web", "hidden/Deployment/billing"]},
    {"card": "oom-loop", "level": "workload", "target": "hidden/db-0/db", "kind": "detected", "action": "raise"}
  ],
  "risks": [
    {"id": "W1", "level": "workload", "target": "shop/Deployment/api", "card": "c", "severity": "warning", "summary": "s", "action": "a",
     "exposed": ["shop/web-1", "hidden/db-0"]},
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
  "changes": {"previous": "initial-20261217-0400", "new": ["W1|shop/Deployment/api", "N1|worker-1/var"],
    "resolved": ["W2|shop/Deployment/web"], "stillOpen": ["NS1|hidden/quota", "oom-loop|shop/api-1/app"], "calibrated": ["N1|worker-1/var"]},
  "outcomes": {"predicted": 2, "missed": 1, "notHappened": 0, "items": [
    {"key": "W1|shop/Deployment/api", "result": "predicted", "at": "2026-12-18T03:00:00Z", "leadMinutes": 40},
    {"key": "N1|worker-1/var", "result": "predicted", "at": "2026-12-18T03:00:00Z", "leadMinutes": 90},
    {"key": "oom-loop|hidden/db-0/db", "result": "missed", "at": "2026-12-18T03:00:00Z"}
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
	if !reflect.DeepEqual(impact, []interface{}{"shop/Deployment/web"}) {
		t.Errorf("impact = %v", impact)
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
		"new":        []interface{}{"W1|shop/Deployment/api"},
		"resolved":   []interface{}{},
		"stillOpen":  []interface{}{"oom-loop|shop/api-1/app"},
		"calibrated": []interface{}{},
	}
	if !reflect.DeepEqual(changes, wantChanges) {
		t.Errorf("changes = %v, want %v", changes, wantChanges)
	}

	outcomes := got["outcomes"].(map[string]interface{})
	if outcomes["predicted"] != float64(1) || outcomes["missed"] != float64(0) || outcomes["notHappened"] != float64(0) {
		t.Errorf("outcomes counts = %v, want only the visible predicted one", outcomes)
	}
	if n := len(outcomes["items"].([]interface{})); n != 1 {
		t.Errorf("outcomes items = %d, want 1", n)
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
