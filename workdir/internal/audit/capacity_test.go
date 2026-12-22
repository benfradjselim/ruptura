package audit

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
	"github.com/benfradjselim/ruptura/internal/sources"
)

func TestParseNode_AcceptsPods(t *testing.T) {
	tests := []struct {
		name, spec string
		want       bool
	}{
		{"plain", `{}`, true},
		{"cordoned", `{"unschedulable":true}`, false},
		{"control plane", `{"taints":[{"key":"node-role.kubernetes.io/master","effect":"NoSchedule"}]}`, false},
		{"evicting", `{"taints":[{"key":"dedicated","effect":"NoExecute"}]}`, false},
		{"soft taint", `{"taints":[{"key":"spot","effect":"PreferNoSchedule"}]}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			n, err := parseNode(json.RawMessage(`{"metadata":{"name":"n1"},"spec":` + tt.spec + `}`))
			if err != nil {
				t.Fatal(err)
			}
			if got := n.acceptsPods(); got != tt.want {
				t.Fatalf("acceptsPods = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestC3RoomForNewPods(t *testing.T) {
	c := Cluster{Now: now,
		Nodes: []Node{{Name: "n1", AllocCPU: 10, AllocMem: 10 * gib}, {Name: "n2", AllocCPU: 10, AllocMem: 10 * gib},
			{Name: "master", AllocCPU: 10, AllocMem: 10 * gib, Tainted: true}},
		Series: Series{Requests: map[string][]failuremodes.Sample{
			// 14 to 18.8 cores of 20 over 5 days: full in a day and a quarter.
			"n1/cpu":        line(41, 3*time.Hour, 7, 0.06),
			"n2/cpu":        line(41, 3*time.Hour, 7, 0.06),
			"master/cpu":    line(41, 3*time.Hour, 9.9, 0),
			"n1/memory":     line(41, 3*time.Hour, 5*gib, 0),
			"master/memory": line(41, 3*time.Hour, gib, 0.2*gib),
		}}}

	risks, _, _ := Evaluate(c)

	if ids(risks) != "C3:"+roomTarget("cpu") || risks[0].Card != "node-capacity-cpu" || risks[0].Deadline == nil {
		t.Fatalf("risks = %s %+v", ids(risks), risks)
	}
	if text := evidenceText(risks[0]); !strings.Contains(text, "20.0 cores on 2 nodes") || !strings.Contains(text, "now at 94 % of the limit") {
		t.Fatalf("evidence = %q", text)
	}
	checkRange(t, risks[0])
}

func TestC2NodeLoss(t *testing.T) {
	node := func(name string, cpu, mem float64) Node { return Node{Name: name, AllocCPU: cpu, AllocMem: mem * gib} }
	pod := func(name, on string, cpu, mem float64) Pod {
		return running("shop", name, on, Container{Name: "c", CPURequest: cpu, MemRequest: mem * gib, MemLimit: mem * gib})
	}
	static := pod("etcd", "n1", 6, 1)
	static.Owner, static.OwnerKind = "", ""
	tainted := node("n2", 8, 8)
	tainted.Tainted = true
	tests := []struct {
		name     string
		nodes    []Node
		pods     []Pod
		severity string
		summary  string
	}{
		{"memory does not fit", []Node{node("n1", 8, 8), node("n2", 8, 8)}, []Pod{pod("a", "n1", 1, 6), pod("b", "n2", 1, 4)},
			SeverityWarning, "if n1 goes down, 6.0 GiB of memory requests must move but only 4.0 GiB is free on the other nodes"},
		{"CPU does not fit", []Node{node("n1", 8, 8), node("n2", 8, 8)}, []Pod{pod("a", "n1", 3, 1), pod("b", "n2", 6, 1)},
			SeverityWarning, "if n2 goes down, 6.0 cores of CPU requests must move but only 5.0 cores is free on the other nodes"},
		{"a smaller node has no room for the pods of the bigger", []Node{node("n1", 8, 8), node("n2", 8, 2)}, []Pod{pod("a", "n1", 1, 3), pod("b", "n2", 1, 1)},
			SeverityWarning, "if n1 goes down"},
		{"every loss fits", []Node{node("n1", 8, 8), node("n2", 8, 8)}, []Pod{pod("a", "n1", 1, 3), pod("b", "n2", 1, 2)},
			SeverityInfo, "the cluster can lose any one node"},
		{"static pods do not move", []Node{node("n1", 8, 8), node("n2", 4, 8)}, []Pod{static, pod("b", "n2", 1, 1)},
			SeverityInfo, "the cluster can lose any one node"},
		{"one node", []Node{node("n1", 8, 8)}, []Pod{pod("a", "n1", 1, 3)}, SeverityInfo, "only n1 takes ordinary pods"},
		{"the other node is reserved", []Node{node("n1", 8, 8), tainted}, []Pod{pod("a", "n1", 1, 3)}, SeverityInfo, "only n1 takes ordinary pods"},
		{"pods not read", []Node{node("n1", 8, 8), node("n2", 8, 8)}, nil, "", ""},
		{"nodes not read", nil, []Pod{pod("a", "n1", 1, 3)}, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := nodeLoss(Cluster{Now: now, Nodes: tt.nodes, Pods: tt.pods})

			if tt.summary == "" {
				if len(got) != 0 {
					t.Fatalf("want nothing, got %+v", got)
				}
				return
			}
			if len(got) != 1 || got[0].ID != "C2" || got[0].Severity != tt.severity || !strings.HasPrefix(got[0].Summary, tt.summary) {
				t.Fatalf("got %+v, want %s %q", got, tt.severity, tt.summary)
			}
		})
	}
}

func TestCapacityWords(t *testing.T) {
	for _, resource := range []string{"cpu", "memory"} {
		if card := roomCards[resource]; problemText(LangFrench, card) == strings.ReplaceAll(problemKey(card), "_", " ") {
			t.Errorf("no French words for %s", card)
		}
		if target := roomTarget(resource); plainTarget(LangFrench, LevelCluster, target, "") == target {
			t.Errorf("no French name for %q", target)
		}
		if translate(LangFrench, roomAction(resource)) == roomAction(resource) {
			t.Errorf("no French for %q", roomAction(resource))
		}
	}
	const loss = "if n2 goes down, 6.0 cores of CPU requests must move but only 5.0 cores is free on the other nodes"
	if translate(LangFrench, loss) == loss {
		t.Errorf("no French for %q", loss)
	}
	if got := translate(LangFrench, "pod requests, 20.0 cores on 2 nodes"); got != "requests des pods, 20.0 cœurs sur 2 serveurs" {
		t.Errorf("got %q", got)
	}
}

func TestReadSeriesReadsRequestsPerNode(t *testing.T) {
	srv := httptest.NewServer(newFakeAPI())
	defer srv.Close()
	prom := &rangeProm{fakeProm{series: map[string][]sources.RangeSeries{
		QueryRequests: {{Labels: map[string]string{"node": "n1", "resource": "cpu"}, Points: []sources.Point{{T: 1, V: 3.5}}}},
	}}}
	c, _ := Collect(context.Background(), NewKube(srv.URL, "", srv.Client()), prom, nil, Discovery{Has: map[string]bool{"kube_pod_container_resource_requests": true}}, now)

	if got := c.Series.Requests["n1/cpu"]; len(got) != 1 || got[0].Ratio != 3.5 {
		t.Fatalf("requests = %+v", c.Series.Requests)
	}
}
