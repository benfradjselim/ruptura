package discovery

import (
	"strings"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// WorkloadMeta holds the cached Kubernetes metadata for one workload.
type WorkloadMeta struct {
	Namespace  string            `json:"namespace"`
	Kind       string            `json:"kind"`
	Name       string            `json:"name"`
	Replicas   ReplicaStatus     `json:"replicas"`
	Image      string            `json:"image"`
	Resources  ResourceInfo      `json:"resources"`
	Labels     map[string]string `json:"labels"`
	Generation int64             `json:"generation,omitempty"`
	LastDeploy string            `json:"last_deploy"` // RFC3339, empty when unknown
	// ReplicaSet is the ReplicaSet of a Deployment's current template, empty
	// when unknown or for other kinds.
	ReplicaSet string    `json:"replicaset,omitempty"`
	Pods       []PodInfo `json:"pods"`
}

// ReplicaStatus mirrors k8s replica counts.
type ReplicaStatus struct {
	Desired   int `json:"desired"`
	Ready     int `json:"ready"`
	Available int `json:"available"`
}

// ResourceInfo holds requests and limits for the primary container.
type ResourceInfo struct {
	Requests ResourceSet `json:"requests"`
	Limits   ResourceSet `json:"limits"`
}

// ResourceSet is a CPU + memory pair from k8s resource requirements.
type ResourceSet struct {
	CPU    string `json:"cpu,omitempty"`
	Memory string `json:"memory,omitempty"`
}

// PodInfo is a lightweight snapshot of a single pod.
type PodInfo struct {
	Name     string `json:"name"`
	Node     string `json:"node"`
	Status   string `json:"status"`
	Restarts int    `json:"restarts"`
}

// cachedPod stores a pod and its owner reference for later workload association.
type cachedPod struct {
	info PodInfo
	// started is when the pod's first container last started running, zero
	// when it is not running.
	started     time.Time
	namespace   string
	terminating bool   // deletionTimestamp is set
	ownerKind   string // "StatefulSet", "DaemonSet", or "ReplicaSet"
	ownerName   string // direct owner name
	// start is how far the pod got in its start.
	start failuremodes.PodStart
	// missing marks a pod that the last complete LIST did not return.
	missing bool
}

// MetadataCache stores WorkloadMeta and pod data concurrency-safely.
type MetadataCache struct {
	mu        sync.RWMutex
	workloads map[string]*WorkloadMeta // key: "namespace/kind/name"
	changes   []Change
	pods      []cachedPod // all known pods across namespaces
	// podsListed is false until a LIST of the pods succeeds and after one fails.
	podsListed bool
}

func newMetadataCache() *MetadataCache {
	return &MetadataCache{workloads: make(map[string]*WorkloadMeta)}
}

func workloadKey(ns, kind, name string) string {
	return ns + "/" + kind + "/" + name
}

func (c *MetadataCache) setWorkload(ns, kind, name string, m WorkloadMeta) {
	key := workloadKey(ns, kind, name)
	c.mu.Lock()
	c.workloads[key] = &m
	c.mu.Unlock()
}

func (c *MetadataCache) deleteWorkload(ns, kind, name string) {
	key := workloadKey(ns, kind, name)
	c.mu.Lock()
	delete(c.workloads, key)
	c.mu.Unlock()
}

// Get returns the WorkloadMeta for the given workload, with pods filled in.
func (c *MetadataCache) Get(ns, kind, name string) (WorkloadMeta, bool) {
	key := workloadKey(ns, kind, name)
	c.mu.RLock()
	m, ok := c.workloads[key]
	pods := c.podsForWorkload(ns, kind, name)
	c.mu.RUnlock()
	if !ok {
		return WorkloadMeta{}, false
	}
	cp := *m
	cp.Pods = pods
	return cp, true
}

// podsForWorkload matches cached pods against the workload; caller must hold at least RLock.
func (c *MetadataCache) podsForWorkload(ns, kind, name string) []PodInfo {
	var out []PodInfo
	for _, p := range c.pods {
		if p.namespace != ns {
			continue
		}
		switch kind {
		case "StatefulSet", "DaemonSet":
			if p.ownerKind == kind && p.ownerName == name {
				out = append(out, p.info)
			}
		case "Deployment":
			// Pods are owned by a ReplicaSet whose name is <deployment>-<hash>.
			if p.ownerKind == "ReplicaSet" && isRSOwnedBy(p.ownerName, name) {
				out = append(out, p.info)
			}
		}
	}
	return out
}

// isRSOwnedBy returns true when rsName matches "<deploymentName>-<hash>". The
// hash has no dash: api-gateway-7d9f4b6c8 belongs to api-gateway, not to api.
func isRSOwnedBy(rsName, deploymentName string) bool {
	if !strings.HasPrefix(rsName, deploymentName+"-") {
		return false
	}
	suffix := rsName[len(deploymentName)+1:]
	return len(suffix) > 0 && !strings.ContainsAny(suffix, "-/")
}

// ResolvePodOwner returns the owning Deployment/StatefulSet/DaemonSet for a
// pod already observed by the pod watch loop (runPodLoop), or ok=false if
// the pod isn't cached yet or its owner can't be resolved (e.g. a bare Pod
// with no matching controller, or a ReplicaSet whose owning Deployment
// hasn't been listed yet). For ReplicaSet-owned pods (the Deployment case),
// the ReplicaSet name is matched against known Deployment names in the same
// namespace via the same "<deployment>-<hash>" prefix rule podsForWorkload
// already uses for the reverse (workload -> pods) lookup.
func (c *MetadataCache) ResolvePodOwner(ns, podName string) (kind, name string, ok bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()

	var pod *cachedPod
	for i := range c.pods {
		if c.pods[i].namespace == ns && c.pods[i].info.Name == podName {
			pod = &c.pods[i]
			break
		}
	}
	if pod == nil {
		return "", "", false
	}

	switch pod.ownerKind {
	case "StatefulSet", "DaemonSet":
		return pod.ownerKind, pod.ownerName, true
	case "ReplicaSet":
		for _, m := range c.workloads {
			if m.Kind != "Deployment" || m.Namespace != ns {
				continue
			}
			if isRSOwnedBy(pod.ownerName, m.Name) {
				return "Deployment", m.Name, true
			}
		}
	}
	return "", "", false
}

// WorkloadForPodName returns the workload a pod name belongs to, including pods
// that no longer exist, such as those found in seven days of metrics. A cached
// pod is resolved by its owner; another name is matched by the naming rules of
// its controller: <deployment>-<hash>-<id>, <statefulset>-<ordinal> or
// <daemonset>-<id>. The longest matching workload name wins.
func (c *MetadataCache) WorkloadForPodName(ns, podName string) (kind, name string, ok bool) {
	if kind, name, ok := c.ResolvePodOwner(ns, podName); ok {
		return kind, name, true
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, m := range c.workloads {
		if m.Namespace != ns || len(m.Name) <= len(name) || !strings.HasPrefix(podName, m.Name+"-") {
			continue
		}
		suffix := podName[len(m.Name)+1:]
		parts := strings.Split(suffix, "-")
		matches := false
		switch m.Kind {
		case "Deployment":
			matches = len(parts) == 2 && parts[0] != "" && parts[1] != ""
		case "StatefulSet":
			matches = len(parts) == 1 && isDigits(parts[0])
		case "DaemonSet":
			matches = len(parts) == 1 && parts[0] != ""
		}
		if matches {
			kind, name, ok = m.Kind, m.Name, true
		}
	}
	return kind, name, ok
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// PodReplicaSet returns the ReplicaSet that owns a pod, which names the
// release of a Deployment, or ok=false for other owners or unknown pods.
func (c *MetadataCache) PodReplicaSet(ns, podName string) (string, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for i := range c.pods {
		if c.pods[i].namespace == ns && c.pods[i].info.Name == podName {
			return c.pods[i].ownerName, c.pods[i].ownerKind == "ReplicaSet"
		}
	}
	return "", false
}

// PodStarted returns when the first container of a pod last started running,
// or ok=false for an unknown pod or one not running.
func (c *MetadataCache) PodStarted(ns, podName string) (time.Time, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for i := range c.pods {
		if c.pods[i].namespace == ns && c.pods[i].info.Name == podName {
			return c.pods[i].started, !c.pods[i].started.IsZero()
		}
	}
	return time.Time{}, false
}

// PodStart returns how far a pod got in its start. A pod absent from a complete
// LIST is gone; while the pods cannot be listed, its state is unreadable.
func (c *MetadataCache) PodStart(ns, podName string) failuremodes.PodStart {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.podsListed {
		return failuremodes.PodStart{State: failuremodes.PodUnreadable}
	}
	for i := range c.pods {
		if p := &c.pods[i]; p.namespace == ns && p.info.Name == podName && !p.missing && !p.terminating {
			return p.start
		}
	}
	return failuremodes.PodStart{State: failuremodes.PodGone}
}

// podsRead records the result of a LIST of the pods. Cached pods it did not
// return were deleted while no watch was open.
func (c *MetadataCache) podsRead(listed map[string]bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.podsListed = true
	for i := range c.pods {
		c.pods[i].missing = !listed[c.pods[i].namespace+"/"+c.pods[i].info.Name]
	}
}

func (c *MetadataCache) podsUnread() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.podsListed = false
}

// PodRetiring reports whether a pod is on its way out: it is terminating, or it
// belongs to a ReplicaSet its Deployment no longer runs, as during a rollout or
// a rollback. Unknown pods and Deployments whose current ReplicaSet is unknown
// are not retiring.
func (c *MetadataCache) PodRetiring(ns, podName string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for i := range c.pods {
		p := &c.pods[i]
		if p.namespace != ns || p.info.Name != podName {
			continue
		}
		if p.terminating {
			return true
		}
		if p.ownerKind != "ReplicaSet" {
			return false
		}
		for _, m := range c.workloads {
			if m.Kind == "Deployment" && m.Namespace == ns && isRSOwnedBy(p.ownerName, m.Name) {
				return m.ReplicaSet != "" && m.ReplicaSet != p.ownerName
			}
		}
		return false
	}
	return false
}

func (c *MetadataCache) upsertPod(p cachedPod) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, existing := range c.pods {
		if existing.namespace == p.namespace && existing.info.Name == p.info.Name {
			c.pods[i] = p
			return
		}
	}
	c.pods = append(c.pods, p)
}

func (c *MetadataCache) deletePod(ns, name string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.pods[:0]
	for _, p := range c.pods {
		if p.namespace == ns && p.info.Name == name {
			continue
		}
		out = append(out, p)
	}
	c.pods = out
}
