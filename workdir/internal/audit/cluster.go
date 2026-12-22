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
	// Tainted marks a taint that keeps ordinary pods away.
	Tainted bool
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
	Certificates []Certificate
	Has          map[string]bool
	PromURL      string
	SeriesDepth  time.Duration
	ObjectsKnown map[string]bool
	// Acknowledged holds the note of each object acknowledged by its owner,
	// keyed by ackKey.
	Acknowledged map[string]string
}

// Series holds the time series of one pass, keyed by target. Values are ratios
// to their limit, except ContainerMem, NodeMemBytes and Requests.
type Series struct {
	// ContainerMem is the working set of ns/pod/container, in bytes.
	ContainerMem map[string][]failuremodes.Sample
	// NodeMemBytes is the working set of all pods on a node, in bytes.
	NodeMemBytes map[string][]failuremodes.Sample
	// Requests is what the pods placed on node/resource ask for, in cores or
	// bytes.
	Requests map[string][]failuremodes.Sample
	// DiskUsed is used over size per node:mountpoint.
	DiskUsed map[string][]failuremodes.Sample
	// VolumeUsed is used over capacity per ns/persistentvolumeclaim.
	VolumeUsed map[string][]failuremodes.Sample
	// QuotaUsed is used over hard per ns/quota/resource.
	QuotaUsed map[string][]failuremodes.Sample
}

// Queries the series come from, shown as evidence.
const (
	QueryContainerMem = `max by (namespace, pod, container) (container_memory_working_set_bytes{container!="",container!="POD"})`
	QueryNodeMem      = `sum by (node) (container_memory_working_set_bytes{container!="",container!="POD"})`
	QueryRequests     = `sum by (node, resource) (kube_pod_container_resource_requests{resource=~"cpu|memory",node!=""} * on (namespace, pod) group_left() (max by (namespace, pod) (kube_pod_status_phase{phase=~"Pending|Running"}) == 1))`
	QueryDiskUsed     = `1 - node_filesystem_avail_bytes{fstype!~"tmpfs|overlay|squashfs|nsfs|ramfs"} / node_filesystem_size_bytes{fstype!~"tmpfs|overlay|squashfs|nsfs|ramfs"}`
	QueryVolumeUsed   = `max by (namespace, persistentvolumeclaim) (1 - kubelet_volume_stats_available_bytes / kubelet_volume_stats_capacity_bytes)`
	QueryQuotaUsed    = `kube_resourcequota{type="used"} / on (namespace, resourcequota, resource) (kube_resourcequota{type="hard"} > 0)`
)
