package audit

import (
	"fmt"
	"slices"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// roomResources are what the scheduler counts to place a pod, with the catalog
// card behind each.
var (
	roomResources = []string{"cpu", "memory"}
	roomCards     = map[string]string{"cpu": "node-capacity-cpu", "memory": "node-capacity-memory"}
	roomNames     = map[string]string{"cpu": "CPU", "memory": "memory"}
)

// acceptsPods reports whether a pod without special tolerations can be placed
// on the node.
func (n Node) acceptsPods() bool { return !n.Unschedulable && !n.Tainted }

func (n Node) allocatable(resource string) float64 {
	if resource == "cpu" {
		return n.AllocCPU
	}
	return n.AllocMem
}

func (ct Container) request(resource string) float64 {
	if resource == "cpu" {
		return ct.CPURequest
	}
	return ct.MemRequest
}

// openNodes are the nodes that take ordinary pods.
func openNodes(c Cluster) []Node {
	return slices.DeleteFunc(slices.Clone(c.Nodes), func(n Node) bool { return !n.acceptsPods() })
}

func roomTarget(resource string) string { return "room for new pods (" + roomNames[resource] + ")" }

func roomAction(resource string) string {
	return "Add a node or lower " + roomNames[resource] + " requests that exceed real use, before new pods cannot be placed"
}

// C3: the date when the nodes that take ordinary pods have no room left. The
// sum over the nodes is the last possible date: a big pod is refused sooner.
func roomForPods(c Cluster) []Risk {
	nodes := openNodes(c)
	var out []Risk
	for _, resource := range roomResources {
		total := 0.0
		for _, n := range nodes {
			total += n.allocatable(resource)
		}
		samples := roomUsed(c.Series.Requests, nodes, resource, total)
		if len(samples) == 0 {
			continue
		}
		base := Risk{
			ID: "C3", Level: LevelCluster, Target: roomTarget(resource), Card: roomCards[resource],
			Summary:  "requests keep rising: once " + roomNames[resource] + " is all requested, new pods stay Pending; a big pod can be refused sooner",
			Evidence: []Evidence{{Query: QueryRequests, Value: fmt.Sprintf("pod requests, %s on %d node%s", amountText(resource, total), len(nodes), plural(len(nodes)))}},
			Action:   roomAction(resource),
		}
		if risk, ok := horizonTrend(base, samples, FloorNodeTrend, c.Now); ok {
			out = append(out, risk)
		}
	}
	return out
}

// roomUsed is the share of the resource requested on the nodes over time.
func roomUsed(requests map[string][]failuremodes.Sample, nodes []Node, resource string, total float64) []failuremodes.Sample {
	if total <= 0 {
		return nil
	}
	sums := map[int64]failuremodes.Sample{}
	for _, n := range nodes {
		for _, s := range requests[n.Name+"/"+resource] {
			sum := sums[s.At.UnixNano()]
			sums[s.At.UnixNano()] = failuremodes.Sample{At: s.At, Ratio: sum.Ratio + s.Ratio/total}
		}
	}
	out := make([]failuremodes.Sample, 0, len(sums))
	for _, s := range sums {
		out = append(out, s)
	}
	sortSamples(out)
	return out
}

// loss is what one resource needs when a node goes down.
type loss struct {
	node, resource string
	need, room     float64
}

// C2: whether the other nodes can take the pods of a lost one. The answer is
// given when it is yes too.
func nodeLoss(c Cluster) []Risk {
	nodes := openNodes(c)
	if len(nodes) == 0 || len(c.Pods) == 0 {
		return nil
	}
	base := Risk{ID: "C2", Level: LevelCluster, Target: "loss of a node", Card: CardNMinusOne, Severity: SeverityInfo,
		Evidence: []Evidence{{Query: "pod requests and node allocatable", Value: fmt.Sprintf("%d node%s taking ordinary pods", len(nodes), plural(len(nodes)))}}}
	if len(nodes) == 1 {
		base.Summary = "only " + nodes[0].Name + " takes ordinary pods: if it goes down, they all stop until it is back"
		base.Action = "Accept this risk, or add nodes if the applications must survive the loss of one"
		return []Risk{base}
	}
	worst, fits := worstLoss(c, nodes)
	if fits {
		base.Summary = "the cluster can lose any one node: the requests of its pods fit on the others in total; pods without requests and placement rules are not counted"
		base.Action = "Nothing to do; check again after adding workloads"
		return []Risk{base}
	}
	base.Target, base.Severity = "busiest node "+worst.node, SeverityWarning
	base.Summary = fmt.Sprintf("if %s goes down, %s of %s requests must move but only %s is free on the other nodes",
		worst.node, amountText(worst.resource, worst.need), roomNames[worst.resource], amountText(worst.resource, worst.room))
	base.Action = "Add a node or lower requests that exceed real use before the next node failure or upgrade"
	return []Risk{base}
}

// worstLoss is the busiest node whose pods do not fit on the others, and
// whether every loss fits. Resources compare by their share of the node.
func worstLoss(c Cluster, nodes []Node) (worst loss, fits bool) {
	busiest := 0.0
	for _, resource := range roomResources {
		requested, movable := requestsByNode(c.Pods, resource)
		for _, lost := range nodes {
			l := loss{node: lost.Name, resource: resource, need: movable[lost.Name]}
			known := true
			for _, n := range nodes {
				known = known && n.allocatable(resource) > 0
				if n.Name != lost.Name {
					l.room += max(0, n.allocatable(resource)-requested[n.Name])
				}
			}
			if busy := l.need / lost.allocatable(resource); known && l.need > l.room && busy > busiest {
				worst, busiest = l, busy
			}
		}
	}
	return worst, busiest == 0
}

// requestsByNode sums the requests of the placed pods per node, and those of
// the pods created again elsewhere when the node is lost: not the ones of a
// DaemonSet, nor the static and bare pods.
func requestsByNode(pods []Pod, resource string) (requested, movable map[string]float64) {
	requested, movable = map[string]float64{}, map[string]float64{}
	for _, p := range pods {
		if p.Phase != "Running" && p.Phase != "Pending" {
			continue
		}
		for _, ct := range p.Containers {
			requested[p.Node] += ct.request(resource)
			if p.OwnerKind != "DaemonSet" && p.OwnerKind != "" {
				movable[p.Node] += ct.request(resource)
			}
		}
	}
	return requested, movable
}

func amountText(resource string, v float64) string {
	if resource == "cpu" {
		return fmt.Sprintf("%.1f cores", v)
	}
	return sizeText(v)
}
