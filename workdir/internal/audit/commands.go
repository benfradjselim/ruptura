package audit

import (
	"slices"
	"strings"
)

// involved is what a command is about, with real names.
type involved struct {
	level    string
	target   string
	workload string
	kind     string
	pods     []Pod
	// named is the pod the action of the engine names, if any.
	named string
}

func involvedIn(level, workload, target string, objects []string, action string, pods []Pod) involved {
	s := involved{level: level, target: target, workload: workload, pods: pods, kind: workloadKind(append([]string{target}, objects...), pods)}
	words := strings.FieldsFunc(action, func(r rune) bool { return r == ' ' || r == ',' })
	for _, p := range pods {
		if slices.Contains(words, p.Name) {
			s.named = p.Name
		}
	}
	return s
}

// workloadKind reads the kind in the engine's namespace/Kind/name, else in the
// owner of the pods.
func workloadKind(objects []string, pods []Pod) string {
	for _, object := range objects {
		parts := strings.Split(object, "/")
		if len(parts) == 3 && parts[1] != strings.ToLower(parts[1]) {
			return strings.ToLower(parts[1])
		}
	}
	if len(pods) == 0 {
		return ""
	}
	switch pods[0].OwnerKind {
	case "":
		return "pod"
	case "ReplicaSet":
		return "deployment"
	}
	return strings.ToLower(pods[0].OwnerKind)
}

// split is the namespace and the name of the workload.
func (s involved) split() (ns, name string) {
	ns, name, _ = strings.Cut(s.workload, "/")
	return ns, name
}

func (s involved) events() string {
	ns, _, _ := strings.Cut(s.target, "/")
	return "oc get events -n " + ns + " --sort-by=.lastTimestamp"
}

// failing is the container to look at first: the one that waits or was
// OOM killed, then the one with the most restarts.
func (s involved) failing() (Pod, Container, bool) {
	var pod Pod
	var container Container
	found := false
	weight := func(ct Container) int {
		w := ct.Restarts
		if ct.Waiting != "" || ct.LastReason == "OOMKilled" {
			w += 1 << 20
		}
		return w
	}
	for _, p := range s.pods {
		if s.named != "" && p.Name != s.named {
			continue
		}
		for _, ct := range p.Containers {
			if !found || weight(ct) > weight(container) {
				pod, container, found = p, ct, true
			}
		}
	}
	return pod, container, found
}

func (s involved) top(pod string) string {
	if s.named != "" {
		pod = s.named
	}
	ns, _ := s.split()
	if pod == "" {
		return "oc adm top pod -n " + ns + " --containers"
	}
	return "oc adm top pod " + pod + " -n " + ns + " --containers"
}

// previousLogs reads the container that failed. Without a restart there is no
// previous container to read.
func (s involved) previousLogs() string {
	pod, ct, found := s.failing()
	if !found || ct.Restarts == 0 {
		return s.describePod()
	}
	return "oc logs " + pod.Name + " -c " + ct.Name + " -n " + pod.Namespace + " --previous --tail=50"
}

func (s involved) describePod() string {
	pod, _, found := s.failing()
	if !found {
		return s.describe()
	}
	return "oc describe pod " + pod.Name + " -n " + pod.Namespace
}

func (s involved) describe() string {
	ns, name := s.split()
	if s.kind == "" || name == "" {
		return s.events()
	}
	return "oc describe " + s.kind + " " + name + " -n " + ns
}

func (s involved) rolloutHistory() string {
	ns, name := s.split()
	if !slices.Contains([]string{"deployment", "statefulset", "daemonset", "deploymentconfig"}, s.kind) {
		return s.describe()
	}
	return "oc rollout history " + s.kind + "/" + name + " -n " + ns
}
