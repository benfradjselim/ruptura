package audit

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

const (
	platformW1  = 93
	platformNS2 = 52
)

// platformPass is a pass with the counts of the lab: platform posture, one
// tenant workload, one platform failure and Ruptura's own memory risk.
func platformPass() Input {
	in := Input{ID: "p", Type: TypeAuditPass, Now: now, SelfNamespace: "ruptura-h"}
	for i := range platformW1 {
		workload := fmt.Sprintf("openshift-w%d/op", i)
		in.Findings = append(in.Findings, Risk{ID: "W1", Level: LevelWorkload, Target: workload, Workload: workload, Action: "Set a memory limit"})
	}
	for i := range platformNS2 {
		in.Findings = append(in.Findings, Risk{ID: "NS2", Level: LevelNamespace, Target: fmt.Sprintf("openshift-w%d", i), Action: "Add a LimitRange"})
	}
	in.Findings = append(in.Findings,
		Risk{ID: "W1", Level: LevelWorkload, Target: "shop/api", Workload: "shop/api", Action: "Set a memory limit"},
		Risk{ID: "C1", Level: LevelCluster, Target: "openshift-etcd/guard", Action: "Allow at least one disruption"},
		Risk{ID: "NS2", Level: LevelNamespace, Target: "ruptura-h", Action: "Add a LimitRange"})
	in.Risks = []Risk{
		{ID: "W2", Level: LevelWorkload, Target: "ruptura-h/engine-0/engine", Workload: "ruptura-h/engine", Calibration: Ready, Deadline: at(5 * time.Hour), Summary: "peak near the limit"},
		{ID: "N2", Level: LevelNode, Target: "n1", Calibration: Ready, Deadline: at(6 * time.Hour)},
	}
	in.Ongoing = []Ongoing{{Card: CardCrashLoop, Level: LevelWorkload, Target: "openshift-dns/dns-1/dns", Workload: "openshift-dns/dns", Kind: "detected"}}
	return in
}

func TestBuild_PlatformPostureLeavesThePriorities(t *testing.T) {
	r, _ := Build(platformPass(), NewLedger())

	if got := ids(r.Findings); got != "W1:shop/api,C1:openshift-etcd/guard" {
		t.Fatalf("findings = %s", got)
	}
	if r.Platform.Counts["W1"] != platformW1 || r.Platform.Counts["NS2"] != platformNS2 || len(r.Platform.Items) != platformW1+platformNS2 {
		t.Fatalf("platform counts %v, %d items", r.Platform.Counts, len(r.Platform.Items))
	}
	for _, item := range r.Platform.Items {
		if item.Action != "" || item.Advice != nil {
			t.Fatalf("%s has an action: %q", item.Key(), item.Action)
		}
	}
	if len(r.Ongoing) != 1 || r.Ongoing[0].Target != "openshift-dns/dns" {
		t.Fatalf("a platform failure must stay: %+v", r.Ongoing)
	}
}

func TestBuild_PlatformW1WithADeadlineLeavesTheRisks(t *testing.T) {
	in := Input{ID: "p", Now: now, Risks: []Risk{
		{ID: "W1", Level: LevelWorkload, Target: "kube-system/a", Workload: "kube-system/a", Calibration: Ready, Deadline: at(time.Hour)},
		{ID: "W3", Level: LevelWorkload, Target: "kube-system/b-1/c", Workload: "kube-system/b", Calibration: Ready, Deadline: at(time.Hour)},
	}}

	r, _ := Build(in, NewLedger())

	if ids(r.Risks) != "W3:kube-system/b" || ids(r.Platform.Items) != "W1:kube-system/a" {
		t.Fatalf("risks %s, platform %s", ids(r.Risks), ids(r.Platform.Items))
	}
}

func TestBuild_RupturaHasItsOwnBlock(t *testing.T) {
	r, _ := Build(platformPass(), NewLedger())

	if ids(r.Risks) != "N2:n1" || ids(r.Ruptura.Risks) != "W2:ruptura-h/engine" || ids(r.Ruptura.Findings) != "NS2:ruptura-h" {
		t.Fatalf("risks %s, ruptura %+v", ids(r.Risks), r.Ruptura)
	}
	if md := Markdown(r); !strings.Contains(md, "ruptura-h/engine") || !strings.Contains(md, "peak near the limit") {
		t.Fatalf("the memory risk of Ruptura is not shown:\n%s", md)
	}
}

func TestBuild_MovedEntriesAreNotResolvedOrNew(t *testing.T) {
	first, ledger := Build(platformPass(), NewLedger())
	in := platformPass()
	in.Previous, in.Now = &first, now.Add(PassInterval)

	r, _ := Build(in, ledger)

	if !r.Changes.Empty() {
		t.Fatalf("new %d, resolved %d", len(r.Changes.New), len(r.Changes.Resolved))
	}
}

func TestCRStatus_CutsTheBlocks(t *testing.T) {
	r, _ := Build(platformPass(), NewLedger())

	status, err := CRStatus(r)
	if err != nil {
		t.Fatal(err)
	}

	data, _ := json.Marshal(status["platform"])
	var got Posture
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if status["truncated"] != true || len(got.Items) != maxListEntries || got.Counts["W1"] != platformW1 {
		t.Fatalf("truncated %v, %d items, counts %v", status["truncated"], len(got.Items), got.Counts)
	}
}

func TestIsPlatform(t *testing.T) {
	for ns, want := range map[string]bool{
		"openshift-dns": true, "openshift": true, "kube-system": true, "default": true,
		"shop": false, "openshiftish": false, "": false, "ruptura-system": false,
	} {
		if isPlatform(ns) != want {
			t.Errorf("isPlatform(%q) = %v", ns, !want)
		}
	}
}
