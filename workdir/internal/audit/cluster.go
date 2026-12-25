package audit

import (
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// QoS classes, in eviction order.
const (
	QoSBestEffort = "BestEffort"
	QoSBurstable  = "Burstable"
	QoSGuaranteed = "Guaranteed"
)

// Container is the part of a container spec and status the rules read.
type Container struct {
	Name        string
	MemLimit    float64
	MemRequest  float64
	CPURequest  float64
	Restarts    int
	Waiting     string
	LastReason  string
	LastEndedAt time.Time
	// StoppedReason and StoppedAt are set while the container is down after a
	// failure, before Kubernetes starts it again, if it does.
	StoppedReason string
	StoppedAt     time.Time
}

// Pod is a pod as the rules read it.
type Pod struct {
	Namespace  string
	Name       string
	Node       string
	Owner      string
	OwnerKind  string
	QoS        string
	Phase      string
	Created    time.Time
	Containers []Container
}

// Ref is namespace/name.
func (p Pod) Ref() string { return p.Namespace + "/" + p.Name }

// Workload is namespace/owner, or the pod when it has no owner.
func (p Pod) Workload() string {
	if p.Owner == "" {
		return p.Ref()
	}
	return p.Namespace + "/" + p.Owner
}

// Node is a node as the rules read it.
type Node struct {
	Name          string
	AllocMem      float64
	AllocCPU      float64
	Unschedulable bool
	// Addresses are the node IPs, to name nodes in series labelled by IP.
	Addresses []string
}

// Quota is one ResourceQuota with its current status.
type Quota struct {
	Namespace string
	Name      string
	Hard      map[string]float64
	Used      map[string]float64
}

// PDB is one PodDisruptionBudget with its status.
type PDB struct {
	Namespace          string
	Name               string
	MinAvailable       string
	MaxUnavailable     string
	ExpectedPods       int
	CurrentHealthy     int
	DisruptionsAllowed int
}

// Cluster is everything the rules read in one pass: objects from the API and
// series from Prometheus merged with the engine's own samples.
type Cluster struct {
	Now          time.Time
	Nodes        []Node
	Pods         []Pod
	Namespaces   []string
	LimitRanges  map[string]bool
	Quotas       []Quota
	PDBs         []PDB
	Series       Series
	Has          map[string]bool
	PromURL      string
	SeriesDepth  time.Duration
	ObjectsKnown map[string]bool
	// Acknowledged holds the note of each object acknowledged by its owner,
	// keyed by ackKey.
	Acknowledged map[string]string
	// Labels are those of the namespaces and workloads, keyed by ackKey. Two
	// workloads of different kinds can share a name.
	Labels map[string][]map[string]string
	// Stops is how often each workload stopped over the period.
	Stops stopCounts
}

// Series holds the time series of one pass, keyed by target. Values are ratios
// to their limit, except ContainerMem and NodeMemBytes, in bytes.
type Series struct {
	// ContainerMem is the working set of ns/pod/container, in bytes.
	ContainerMem map[string][]failuremodes.Sample
	// NodeMemBytes is the working set of all pods on a node, in bytes.
	NodeMemBytes map[string][]failuremodes.Sample
	// DiskUsed is used over size per node:mountpoint.
	DiskUsed map[string][]failuremodes.Sample
	// QuotaUsed is used over hard per ns/quota/resource.
	QuotaUsed map[string][]failuremodes.Sample
}

// Queries the series come from, shown as evidence.
const (
	QueryContainerMem = `max by (namespace, pod, container) (container_memory_working_set_bytes{container!="",container!="POD"})`
	QueryNodeMem      = `sum by (node) (container_memory_working_set_bytes{container!="",container!="POD"})`
	QueryDiskUsed     = `1 - node_filesystem_avail_bytes{fstype!~"tmpfs|overlay|squashfs|nsfs|ramfs"} / node_filesystem_size_bytes{fstype!~"tmpfs|overlay|squashfs|nsfs|ramfs"}`
	QueryQuotaUsed    = `kube_resourcequota{type="used"} / on (namespace, resourcequota, resource) kube_resourcequota{type="hard"}`
)
