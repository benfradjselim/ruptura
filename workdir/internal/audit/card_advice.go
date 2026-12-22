package audit

import "strings"

const (
	causeNotProven  = "Not proven: the audit sees the failure, not its cause"
	effectGeneric   = "The failure leaves the next report once its cause is fixed"
	causeNotRenewed = "It was not renewed at the usual time; why is not proven"
	effectRenewed   = "The expiry date moves later and the deadline goes away"
)

// cardAdvice is the advice on a workload failure other than memory. The action
// stays the one of the engine or of the card.
func cardAdvice(card string, s involved) Advice {
	switch card {
	case CardCrashLoop, "crash_loop", "recurrent_failure":
		return Advice{Cause: exitCause(s), Command: s.previousLogs(), Effect: "The container stays up and its restart count stops rising"}
	case "cpu_throttling":
		return Advice{Cause: "The containers ask for more CPU than their limit gives", Command: s.top(""), Effect: "Throttling stops and response times come back to normal"}
	case "startup_stuck":
		return Advice{Cause: exitCause(s), Command: s.describePod(), Effect: "The container starts and the pod becomes ready"}
	case "replicas_unavailable":
		return Advice{Cause: exitCause(s), Command: s.describePod(), Effect: "The missing replicas become ready"}
	case "rollout_stuck":
		return Advice{Cause: "The pods of the new revision do not become ready in time", Command: s.rolloutHistory(), Effect: "The rollout completes, or the previous revision serves again"}
	case "replica_divergence":
		return Advice{Cause: "One replica grows while the others stay flat: its state or its node is the likely cause", Command: s.top(""), Effect: "The new pod grows like its replicas; if it does not, the cause is in what this replica handles"}
	case "release_regression":
		return Advice{Cause: "Memory grows faster since the last release", Command: s.rolloutHistory(), Effect: "Memory grows as it did before the release"}
	}
	return Advice{Cause: causeNotProven, Command: s.describePod(), Effect: effectGeneric}
}

// exitCause says what Kubernetes reports on the failing container.
func exitCause(s involved) string {
	_, ct, _ := s.failing()
	var facts []string
	if ct.Waiting != "" {
		facts = append(facts, "waits on "+ct.Waiting)
	}
	if ct.LastReason != "" {
		facts = append(facts, "last ended with "+ct.LastReason)
	}
	if len(facts) == 0 {
		return causeNotProven
	}
	return "Container " + ct.Name + " " + strings.Join(facts, " and ") + "; why is not proven"
}

// objectAdvice is the advice on nodes, namespaces and the cluster.
func objectAdvice(rule string, s involved) Advice {
	first, rest, _ := strings.Cut(s.target, "/")
	name, _, _ := strings.Cut(rest, "/")
	node, _, _ := strings.Cut(s.target, ":")
	switch rule {
	case "N1":
		return Advice{Cause: "Something keeps writing on this disk: logs, images or emptyDir volumes", Command: "oc get --raw /api/v1/nodes/" + node + "/proxy/stats/summary", Effect: "Disk use levels off and the deadline goes away"}
	case "N2":
		return Advice{Cause: "The pods of the node may use more memory than it has", Command: "oc describe node " + node, Effect: "Under memory pressure fewer pods are evicted, and not the important ones first"}
	case "NS3":
		return Advice{Cause: "The application keeps writing on this volume without removing old data", Command: "oc describe pvc " + name + " -n " + first, Effect: "Volume use levels off and the deadline goes away"}
	case "NS1":
		return Advice{Cause: "The namespace keeps using more of its quota", Command: "oc describe quota " + name + " -n " + first, Effect: "New pods keep being accepted"}
	case "NS2":
		return Advice{Cause: "Nothing gives new pods a default memory limit", Command: "oc describe limitrange -n " + first, Effect: "New pods get a memory limit; running pods keep theirs until they restart"}
	case "C1":
		return Advice{Cause: "The budget asks for every replica to stay up", Command: "oc describe pdb " + name + " -n " + first, Effect: "A node drain or a cluster upgrade can move the pods"}
	case "C3":
		return Advice{Cause: "The pods ask for more and more of what the nodes have", Command: "oc describe nodes", Effect: "New pods keep being placed"}
	case "C4":
		return Advice{Cause: causeNotRenewed, Command: certificateCommand(s.target), Effect: effectRenewed}
	case "NS4":
		return Advice{Cause: causeNotRenewed, Command: "oc describe certificate " + name + " -n " + first, Effect: effectRenewed}
	case "C2":
		return Advice{Cause: "The other nodes have too little room for these requests", Command: lossCommand(s.target), Effect: "The cluster keeps running every pod when one node is lost"}
	}
	return Advice{Cause: causeNotProven, Command: objectCommand(s), Effect: effectGeneric}
}

func objectCommand(s involved) string {
	switch {
	case s.level == LevelNode:
		node, _, _ := strings.Cut(s.target, ":")
		node, _, _ = strings.Cut(node, "/")
		return "oc describe node " + node
	case s.level == LevelCluster && !strings.Contains(s.target, "/"):
		return "oc get events -A --sort-by=.lastTimestamp"
	}
	return s.events()
}

// lossCommand shows the busiest node, or all of them when none is named.
func lossCommand(target string) string {
	if node, ok := strings.CutPrefix(target, "busiest node "); ok {
		return "oc describe node " + node
	}
	return "oc describe nodes"
}

// certificateCommand shows the operators that renew the certificates of
// OpenShift, or the events of the control plane elsewhere.
func certificateCommand(target string) string {
	if target == kubernetesAPICert {
		return "oc get events -n kube-system --sort-by=.lastTimestamp"
	}
	return "oc get clusteroperators kube-apiserver ingress etcd service-ca"
}
