package audit

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func TestImpactIsShownOnlyWhenProven(t *testing.T) {
	route := "Route shop/front (shop.example.com) sends outside traffic to it"
	in := Input{ID: "1", Now: now, Impacts: Impacts{"shop/web": {route}},
		Ongoing: []Ongoing{
			{Card: CardCrashLoop, Level: LevelWorkload, Target: "shop/web-1/app", Workload: "shop/web", Kind: "detected"},
			{Card: CardCrashLoop, Level: LevelWorkload, Target: "shop/job-1/app", Workload: "shop/job", Kind: "detected", Impact: []string{"shop/guess"}},
		},
		Risks: []Risk{datedRisk("W3", "shop/web-1/app", "shop/web", now.Add(time.Hour))}}

	report, _ := Build(in, NewLedger())

	job, web := report.Ongoing[0], report.Ongoing[1]
	if job.ImpactProven || len(job.Impact) != 0 {
		t.Errorf("job impact = %v", job.Impact)
	}
	if !web.ImpactProven || !slices.Equal(web.Impact, []string{route}) || !report.Risks[0].ImpactProven {
		t.Errorf("web impact = %v, risk %v", web.Impact, report.Risks[0].Impact)
	}
	text := Markdown(report)
	if !strings.Contains(text, "Impact: not established") || !strings.Contains(text, "Impact: "+route) {
		t.Errorf("markdown:\n%s", text)
	}
}

func TestMissingLimitDoesNotListTheNeighbours(t *testing.T) {
	c := Cluster{Now: now, Nodes: []Node{{Name: "n1", AllocMem: gib}}, LimitRanges: map[string]bool{"shop": true},
		Pods: []Pod{running("shop", "api", "n1", Container{Name: "app"}), running("shop", "db", "n1", Container{Name: "app", MemLimit: mib})}}

	_, findings, _ := Evaluate(c)

	if ids(findings) != "W1:shop/api-rs,C2:loss of a node" || len(findings[0].Exposed) != 0 {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestImpactTextIsShort(t *testing.T) {
	if got := impactText([]string{"a", "b", "c", "d", "e", "f", "g"}); got != "a; b; c; d; e; and 2 more" {
		t.Fatalf("got %q", got)
	}
}
