package mcpserver

import (
	"encoding/json"
	"testing"
)

func TestFlatten_KeepsRupturaAndLeavesPlatformOut(t *testing.T) {
	var r auditReport
	raw := `{"risks":[{"id":"N1","target":"n1:/"}],
		"platform":{"counts":{"W1":93},"items":[{"id":"W1","target":"openshift-dns/dns"}]},
		"ruptura":{"ongoing":[{"card":"oom_killed","target":"ruptura-h/engine"}],"risks":[{"id":"W2","target":"ruptura-h/engine"}],"findings":[{"id":"NS2","target":"ruptura-h"}]}}`
	if err := json.Unmarshal([]byte(raw), &r); err != nil {
		t.Fatal(err)
	}

	got := flatten(r)

	want := []string{"ongoing ruptura-h/engine", "deadline n1:/", "deadline ruptura-h/engine", "configuration ruptura-h"}
	if len(got) != len(want) {
		t.Fatalf("entries = %+v", got)
	}
	for i, w := range want {
		if got[i].Section+" "+got[i].Target != w {
			t.Errorf("entry %d = %s %s, want %s", i, got[i].Section, got[i].Target, w)
		}
	}
	if r.Platform.Counts["W1"] != 93 {
		t.Fatalf("platform counts = %v", r.Platform.Counts)
	}
}

func TestFlattenKeepsScopeAndAcknowledgement(t *testing.T) {
	entry := auditRisk{ID: "W1", Scope: "tenant", Acknowledged: true, AcknowledgedNote: "known"}
	got := flatten(auditReport{Ongoing: []auditOngoing{{Scope: "platform", Acknowledged: true, AcknowledgedNote: "seen"}}, Findings: []auditRisk{entry}})
	if len(got) != 2 || got[0].Scope != "platform" || got[0].AcknowledgedNote != "seen" || got[1].Scope != "tenant" || !got[1].Acknowledged || got[1].AcknowledgedNote != "known" {
		t.Fatalf("entries = %+v", got)
	}
}
