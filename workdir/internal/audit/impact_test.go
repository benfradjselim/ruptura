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

// A Service in front of a workload does not show that anyone uses it.
func TestServiceAloneIsNotAnImpact(t *testing.T) {
	for _, tc := range []struct {
		name, use string
		proven    bool
		en, fr    string
	}{
		{"service", "Service shop/api points to it", false, "not established (exposed by Service shop/api)", "non établi (exposé par le Service shop/api)"},
		{"observed caller", "shop/web calls it (3.0 calls/min observed)", true, "shop/web calls it (3.0 calls/min observed)", "shop/web l'appelle (3.0 appels/min observés)"},
		{"configured caller", "shop/web is configured to call it (API_URL)", true, "shop/web is configured to call it (API_URL)", "shop/web est configurée pour l'appeler (API_URL)"},
		{"route", "Route shop/front sends outside traffic to it", true, "Route shop/front sends outside traffic to it", "Route shop/front lui envoie du trafic extérieur"},
		{"ingress", "Ingress shop/front sends outside traffic to it", true, "Ingress shop/front sends outside traffic to it", "Ingress shop/front lui envoie du trafic extérieur"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := Build(Input{Now: now, Impacts: Impacts{"shop/api": {tc.use}},
				Ongoing: []Ongoing{{Card: CardCrashLoop, Level: LevelWorkload, Target: "shop/api", Workload: "shop/api", Kind: "detected"}}}, NewLedger())

			action := r.FirstPage.Actions[0]
			if r.Ongoing[0].ImpactProven != tc.proven || action.ImpactProven != tc.proven || action.Impact != tc.en {
				t.Fatalf("proven = %v, page = %+v", r.Ongoing[0].ImpactProven, action)
			}
			if fr := Page(r, LangFrench).Actions[0].Impact; fr != tc.fr {
				t.Errorf("french = %q", fr)
			}
			if md := Markdown(r); !strings.Contains(md, "  Impact: "+tc.en+"\n") {
				t.Errorf("detail:\n%s", md)
			}
		})
	}
}

func TestMissingLimitDoesNotListTheNeighbours(t *testing.T) {
	c := Cluster{Now: now, Nodes: []Node{{Name: "n1", AllocMem: gib}}, LimitRanges: map[string]bool{"shop": true},
		Pods: []Pod{running("shop", "api", "n1", Container{Name: "app"}), running("shop", "db", "n1", Container{Name: "app", MemLimit: mib})}}

	_, findings, _ := Evaluate(c)

	if len(findings) != 1 || len(findings[0].Exposed) != 0 {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestImpactTextIsShort(t *testing.T) {
	if got := impactText([]string{"a", "b", "c", "d", "e", "f", "g"}); got != "a; b; c; d; e; and 2 more" {
		t.Fatalf("got %q", got)
	}
}
