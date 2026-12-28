package audit

import (
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// peakCluster is one pod of shop/api whose 1 GiB limit saw one peak at ratio.
func peakCluster(ratio float64, history time.Duration, ct Container) Cluster {
	ct.Name, ct.MemLimit = "app", gib
	pod := running("shop", "api-1", "n1", ct)
	pod.Owner, pod.OwnerKind = "api", "ReplicaSet"
	steps := int(history/time.Hour) + 1
	series := line(steps, time.Hour, 0.5*gib, 0)
	series[steps/2].Ratio = ratio * gib
	return Cluster{Now: now, Pods: []Pod{pod}, Series: Series{ContainerMem: map[string][]failuremodes.Sample{"shop/api-1/app": series}}}
}

func buildWith(c Cluster, ongoing []Ongoing, risks ...Risk) Report {
	report, _ := Build(Input{Now: now, Cluster: c, Ongoing: ongoing, Risks: risks, OOMKills: oomKills(c)}, NewLedger())
	return report
}

func peakOf95(id string) Risk {
	return Risk{ID: id, Level: LevelWorkload, Target: "shop/api-1/app", Workload: "shop/api", Card: CardLimitBelowPeak, Calibration: Ready, Deadline: &now}
}

func TestAdviceOnPeak(t *testing.T) {
	tests := []struct {
		name    string
		cluster Cluster
		limit   string
		says    string
	}{
		{"a peak under 95 % gives a sized limit", peakCluster(0.92, 48*time.Hour, Container{}), "1131Mi", "1131Mi"},
		{"a peak at 95 % hides the real need", peakCluster(0.95, 48*time.Hour, Container{}), "", "real need is unknown"},
		{"an OOM kill hides the real need", peakCluster(0.92, 48*time.Hour, Container{LastReason: "OOMKilled", LastEndedAt: now.Add(-time.Hour)}), "", "real need is unknown"},
		{"under a day of samples gives no size", peakCluster(0.92, 5*time.Hour, Container{}), "", "a full day"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			risk := buildWith(tt.cluster, nil, peakOf95("W2")).Risks[0]

			if risk.Advice == nil || risk.Advice.RecommendedLimit != tt.limit {
				t.Fatalf("advice = %+v, want limit %q", risk.Advice, tt.limit)
			}
			if (risk.Advice.HeadroomFactor == headroomFactor) != (tt.limit != "") {
				t.Fatalf("headroom = %v with limit %q", risk.Advice.HeadroomFactor, tt.limit)
			}
			if !strings.Contains(risk.Action+risk.Advice.Cause, tt.says) {
				t.Fatalf("action %q, cause %q, want %q", risk.Action, risk.Advice.Cause, tt.says)
			}
		})
	}
}

func TestAdviceOnLeakLooksForTheCause(t *testing.T) {
	for _, risk := range []Risk{
		{ID: "W3", Level: LevelWorkload, Target: "shop/api-1/app", Workload: "shop/api", Card: CardMemoryToLimit, Deadline: &now},
		{ID: liveID, Level: LevelWorkload, Target: "shop/Deployment/api", Workload: "shop/api", Card: "saturation", Deadline: &now, Action: "Raise the memory limit"},
	} {
		got := buildWith(peakCluster(0.7, 48*time.Hour, Container{}), nil, risk).Risks[0]

		if !strings.Contains(got.Action, "leak") || !strings.Contains(got.Action, "only buys time") {
			t.Fatalf("%s action = %q", risk.ID, got.Action)
		}
		if got.Advice.RecommendedLimit != "" {
			t.Fatalf("%s sizes a leak: %+v", risk.ID, got.Advice)
		}
		if got.Advice.Command != "oc adm top pod api-1 -n shop --containers" {
			t.Fatalf("%s command = %q", risk.ID, got.Advice.Command)
		}
	}
}

func TestAdviceOnOOMFollowsTheLeak(t *testing.T) {
	cluster := peakCluster(0.9, 48*time.Hour, Container{LastReason: "OOMKilled", LastEndedAt: now.Add(-time.Hour), Restarts: 12})
	oom := Ongoing{Card: "oom_killed", Level: LevelWorkload, Target: "shop/Deployment/api", Workload: "shop/api", Kind: "detected", Action: "Raise the memory limit or find the memory spike"}
	leak := Risk{ID: "W3", Level: LevelWorkload, Target: "shop/api-1/app", Workload: "shop/api", Card: CardMemoryToLimit, Deadline: &now}

	alone := buildWith(cluster, []Ongoing{oom}).Ongoing[0]
	leaking := buildWith(cluster, []Ongoing{oom}, leak).Ongoing[0]

	if !strings.Contains(alone.Advice.Cause, "real need is unknown") || alone.Advice.RecommendedLimit != "" {
		t.Fatalf("advice = %+v", alone.Advice)
	}
	if alone.Advice.Command != "oc logs api-1 -c app -n shop --previous --tail=50" {
		t.Fatalf("command = %q", alone.Advice.Command)
	}
	if !strings.Contains(leaking.Action, "only buys time") {
		t.Fatalf("leak action = %q", leaking.Action)
	}
}

func TestAdviceOnMissingLimitUsesTheObservedPeak(t *testing.T) {
	cluster := peakCluster(0.5, 48*time.Hour, Container{})
	cluster.Pods[0].Containers[0].MemLimit = 0
	risks, findings, _ := Evaluate(cluster)

	report, _ := Build(Input{Now: now, Cluster: cluster, Risks: risks, Findings: findings}, NewLedger())

	var got Risk
	for _, f := range report.Findings {
		if f.ID == "W1" {
			got = f
		}
	}
	if !strings.Contains(got.Action, "app: 615Mi") {
		t.Fatalf("action = %q", got.Action)
	}
}

func TestEveryEntryHasReadOnlyAdvice(t *testing.T) {
	entry := func(id, level, target string) Risk {
		return Risk{ID: id, Level: level, Target: target, Action: "do it"}
	}
	in := Input{Now: now, Cluster: peakCluster(0.5, 48*time.Hour, Container{}),
		Risks: []Risk{entry("N1", LevelNode, "n1:/var"), entry("NS1", LevelNamespace, "shop/quota/pods"),
			{ID: liveID, Level: LevelNode, Target: "n1", Card: "node-disk", Action: "do it", Deadline: &now}},
		Findings: []Risk{entry("N2", LevelNode, "n1"), entry("NS2", LevelNamespace, "shop"), entry("C1", LevelCluster, "shop/db"), entry("C2", LevelCluster, "busiest node n1")}}
	for _, card := range []string{"crash_loop", "cpu_throttling", "startup_stuck", "replicas_unavailable", "rollout_stuck", "replica_divergence", "release_regression", "recurrent_failure", "new_mode"} {
		in.Ongoing = append(in.Ongoing, Ongoing{Card: card, Level: LevelWorkload, Target: "shop/Deployment/" + card, Workload: "shop/" + strings.ReplaceAll(card, "_", "-"), Kind: "detected", Action: "do it"})
	}

	report, _ := Build(in, NewLedger())

	check := func(name, action string, a *Advice) {
		if a == nil || a.Cause == "" || a.Effect == "" || action == "" {
			t.Errorf("%s: action %q, advice %+v", name, action, a)
			return
		}
		if !readOnly(a.Command) {
			t.Errorf("%s: command %q", name, a.Command)
		}
	}
	for _, r := range report.allRisks() {
		check(r.ID, r.Action, r.Advice)
	}
	for _, o := range report.Ongoing {
		check(o.Card, o.Action, o.Advice)
	}
}

func readOnly(command string) bool {
	for _, verb := range []string{"oc get ", "oc describe ", "oc logs ", "oc adm top ", "oc rollout history "} {
		if strings.HasPrefix(command, verb) {
			return true
		}
	}
	return false
}

func TestAdviceUsesKubectlOutsideOpenShift(t *testing.T) {
	report, _ := Build(Input{Now: now, Coverage: Coverage{Platform: "kubernetes"}, Cluster: peakCluster(0.92, 48*time.Hour, Container{}), Risks: []Risk{peakOf95("W2")}}, NewLedger())

	if got := report.Risks[0].Advice.Command; got != "kubectl top pod api-1 -n shop --containers" {
		t.Fatalf("command = %q", got)
	}
}

func TestMarkdownShowsTheAdvice(t *testing.T) {
	text := Markdown(buildWith(peakCluster(0.92, 48*time.Hour, Container{}), nil, peakOf95("W2")))

	for _, want := range []string{"Probable cause: ", "Expected effect: ", "Look first: `oc adm top pod api-1 -n shop --containers`", "1131Mi"} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}
