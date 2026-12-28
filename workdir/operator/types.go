package main

// RupturaInstance is the CRD that users apply to deploy a Ruptura instance.
type RupturaInstance struct {
	APIVersion string                `json:"apiVersion"`
	Kind       string                `json:"kind"`
	Metadata   ObjectMeta            `json:"metadata"`
	Spec       RupturaInstanceSpec   `json:"spec"`
	Status     RupturaInstanceStatus `json:"status,omitempty"`
}

// RupturaInstanceList wraps a list API response.
type RupturaInstanceList struct {
	Items    []RupturaInstance `json:"items"`
	Metadata ListMeta          `json:"metadata"`
}

// RupturaInstanceSpec is the desired state declared by the user.
type RupturaInstanceSpec struct {
	// Image overrides the default Ruptura container image.
	Image string `json:"image,omitempty"`
	// Replicas must be 1 — BadgerDB is single-writer. Allowed for future multi-reader work.
	Replicas int32 `json:"replicas,omitempty"`
	// StorageSize is the PVC size for BadgerDB persistence (default: 10Gi).
	StorageSize string `json:"storageSize,omitempty"`
	// Storage selects where the engine keeps its data.
	Storage StorageConfig `json:"storage,omitempty"`
	// APIKeyRef is the name of a Secret whose "api-key" key becomes RUPTURA_API_KEY.
	APIKeyRef string `json:"apiKeyRef,omitempty"`
	// Edition is "community" or "autopilot" (default: community).
	Edition string `json:"edition,omitempty"`
	// IngestRPS is the token-bucket rate limit on the ingest HTTP server (default: 1000).
	IngestRPS int32 `json:"ingestRPS,omitempty"`
	// Resources sets CPU/memory requests and limits for the Ruptura container.
	Resources ResourceRequirements `json:"resources,omitempty"`
	// Deployment selects how the engine runs.
	Deployment DeploymentConfig `json:"deployment,omitempty"`
	// Level selects what the instance watches.
	Level LevelConfig `json:"level,omitempty"`
	// Input selects how much telemetry the instance collects.
	Input InputConfig `json:"input,omitempty"`
	// Analysis tunes predictions.
	Analysis AnalysisConfig `json:"analysis,omitempty"`
	// Alerting lists where results are sent.
	Alerting AlertingConfig `json:"alerting,omitempty"`
	// Logging sets the engine log level.
	Logging LoggingConfig `json:"logging,omitempty"`
	// Report sets how the reliability audit is written.
	Report ReportConfig `json:"report,omitempty"`
	// Output selects where results are shown.
	Output OutputConfig `json:"output,omitempty"`
}

// Storage types.
const (
	StoragePersistent = "persistent"
	StorageEphemeral  = "ephemeral"

	OnDeleteRetain = "Retain"
	OnDeleteDelete = "Delete"
)

// StorageConfig selects where the engine keeps its data.
type StorageConfig struct {
	// Type is "persistent" (a PVC, the default) or "ephemeral" (an emptyDir,
	// for clusters without working storage; history is lost on restart).
	Type string `json:"type,omitempty"`
	// Size of the volume; overrides storageSize.
	Size string `json:"size,omitempty"`
	// StorageClassName selects the StorageClass of the PVC. Empty uses the
	// cluster default.
	StorageClassName string `json:"storageClassName,omitempty"`
	// OnDelete says what happens to the PVC when the instance is deleted:
	// "Retain" (the default) keeps it with the history, "Delete" removes it.
	OnDelete string `json:"onDelete,omitempty"`
}

// OutputConfig selects where results are shown.
type OutputConfig struct {
	// UI is the Ruptura web console.
	UI UIOutput `json:"ui,omitempty"`
	// ConsolePlugin is the OpenShift console plugin.
	ConsolePlugin ConsolePluginOutput `json:"consolePlugin,omitempty"`
	// MCP is the read-only MCP server for AI assistants.
	MCP MCPOutput `json:"mcp,omitempty"`
}

// MCPOutput controls the read-only MCP server the operator deploys from the
// engine image. It is off unless enabled.
type MCPOutput struct {
	// Enabled deploys the server; nil means false.
	Enabled *bool `json:"enabled,omitempty"`
}

// ConsolePluginOutput controls the OpenShift console plugin the operator
// deploys. It is off unless enabled, so existing instances are unchanged.
type ConsolePluginOutput struct {
	// Enabled deploys the plugin; nil means false.
	Enabled *bool `json:"enabled,omitempty"`
	// Image overrides the plugin image.
	Image string `json:"image,omitempty"`
}

// UIOutput controls the web console the operator deploys.
type UIOutput struct {
	// Enabled deploys the console; nil means true.
	Enabled *bool `json:"enabled,omitempty"`
	// Image overrides the console image.
	Image string `json:"image,omitempty"`
}

// DeploymentConfig selects how the engine runs.
type DeploymentConfig struct {
	Mode string `json:"mode,omitempty"`
}

// LabelSelector selects objects by label.
type LabelSelector struct {
	MatchLabels map[string]string `json:"matchLabels,omitempty"`
}

// LevelConfig selects the watched level and objects.
type LevelConfig struct {
	Scope    string        `json:"scope,omitempty"`
	Selector LabelSelector `json:"selector,omitempty"`
	// NamespaceSelector limits results to namespaces with these labels; empty
	// watches every namespace.
	NamespaceSelector LabelSelector `json:"namespaceSelector,omitempty"`
}

// InputConfig selects the input profile.
type InputConfig struct {
	Profile string `json:"profile,omitempty"`
	// Prometheus is the query endpoint failure modes read. On OpenShift it
	// defaults to the cluster Thanos querier.
	Prometheus *PrometheusSource `json:"prometheus,omitempty"`
	// OTLP configures the OTLP receiver.
	OTLP *OTLPInput `json:"otlp,omitempty"`
}

// PrometheusSource is a Prometheus compatible query endpoint.
type PrometheusSource struct {
	URL           string         `json:"url"`
	TLS           *ClientTLS     `json:"tls,omitempty"`
	Authorization *Authorization `json:"authorization,omitempty"`
}

// AnalysisConfig tunes predictions.
type AnalysisConfig struct {
	Sensitivity string `json:"sensitivity,omitempty"`
	Horizon     string `json:"horizon,omitempty"`
	// SLOTarget is the availability objective in percent, such as 99.9, that
	// error budget burn is read against.
	SLOTarget string `json:"sloTarget,omitempty"`
	// DefaultMemoryLimits gives, per namespace, the usual memory level of
	// pods that set no memory limit, such as 512Mi. Without one, the engine
	// uses the 7-day 99th percentile of the workload plus 20 percent.
	DefaultMemoryLimits map[string]string `json:"defaultMemoryLimits,omitempty"`
	// InferMemoryCeilings turns the 7-day inference off when false.
	InferMemoryCeilings *bool `json:"inferMemoryCeilings,omitempty"`
}

// AlertmanagerChannel sends results to an Alertmanager.
type AlertmanagerChannel struct {
	URL string `json:"url"`
	// ServiceAccountToken sends the instance service account token, as needed by
	// the OpenShift cluster Alertmanager. Never set it for a third party target.
	ServiceAccountToken bool `json:"serviceAccountToken,omitempty"`
}

// AlertChannel is one named destination for results.
type AlertChannel struct {
	Name         string               `json:"name"`
	Alertmanager *AlertmanagerChannel `json:"alertmanager,omitempty"`
}

// AlertingConfig lists alert destinations.
type AlertingConfig struct {
	Channels []AlertChannel `json:"channels,omitempty"`
}

// LoggingConfig sets the engine log level.
type LoggingConfig struct {
	Level string `json:"level,omitempty"`
}

// ReportConfig sets how the reliability audit is written.
type ReportConfig struct {
	// Language of the first page: "en" (default) or "fr".
	Language string `json:"language,omitempty"`
}

// RupturaInstanceStatus is the observed state written back by the operator.
type RupturaInstanceStatus struct {
	Phase             string `json:"phase"`
	ReadyReplicas     int32  `json:"readyReplicas"`
	AvailableReplicas int32  `json:"availableReplicas"`
	Message           string `json:"message"`
	// Operator is the namespace of the operator that manages this instance.
	Operator           string `json:"operator,omitempty"`
	LastReconcileTime  string `json:"lastReconcileTime,omitempty"`
	ObservedGeneration int64  `json:"observedGeneration,omitempty"`
	// Conditions are the standard Available, Progressing and Degraded.
	Conditions []Condition `json:"conditions,omitempty"`
}

// ObjectMeta is a minimal subset of k8s ObjectMeta.
type ObjectMeta struct {
	Name              string            `json:"name"`
	Namespace         string            `json:"namespace"`
	UID               string            `json:"uid,omitempty"`
	Generation        int64             `json:"generation,omitempty"`
	ResourceVersion   string            `json:"resourceVersion,omitempty"`
	DeletionTimestamp *string           `json:"deletionTimestamp,omitempty"`
	Finalizers        []string          `json:"finalizers,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	Annotations       map[string]string `json:"annotations,omitempty"`
	OwnerReferences   []OwnerReference  `json:"ownerReferences,omitempty"`
}

type ListMeta struct {
	ResourceVersion string `json:"resourceVersion"`
}

// ResourceRequirements mirrors k8s v1.ResourceRequirements.
type ResourceRequirements struct {
	Requests map[string]string `json:"requests,omitempty"`
	Limits   map[string]string `json:"limits,omitempty"`
}

// --- Kubernetes resource shapes used during reconciliation ---

type Deployment struct {
	APIVersion string         `json:"apiVersion"`
	Kind       string         `json:"kind"`
	Metadata   ObjectMeta     `json:"metadata"`
	Spec       DeploymentSpec `json:"spec"`
}

type DeploymentSpec struct {
	Replicas int32                  `json:"replicas"`
	Selector map[string]interface{} `json:"selector"`
	Strategy map[string]interface{} `json:"strategy,omitempty"`
	Template PodTemplateSpec        `json:"template"`
}

type PodTemplateSpec struct {
	Metadata ObjectMeta `json:"metadata"`
	Spec     PodSpec    `json:"spec"`
}

type PodSpec struct {
	ServiceAccountName string              `json:"serviceAccountName,omitempty"`
	SecurityContext    *PodSecurityContext `json:"securityContext,omitempty"`
	Containers         []Container         `json:"containers"`
	Volumes            []Volume            `json:"volumes,omitempty"`
}

type PodSecurityContext struct {
	RunAsNonRoot   bool            `json:"runAsNonRoot"`
	RunAsUser      int64           `json:"runAsUser,omitempty"`
	FSGroup        int64           `json:"fsGroup,omitempty"`
	SeccompProfile *SeccompProfile `json:"seccompProfile,omitempty"`
}

// SeccompProfile selects the seccomp filter of a pod.
type SeccompProfile struct {
	Type string `json:"type"`
}

// Capabilities adds or drops Linux capabilities of a container.
type Capabilities struct {
	Drop []string `json:"drop,omitempty"`
}

type Container struct {
	Name            string                    `json:"name"`
	Image           string                    `json:"image"`
	Command         []string                  `json:"command,omitempty"`
	Args            []string                  `json:"args,omitempty"`
	Ports           []ContainerPort           `json:"ports,omitempty"`
	Env             []EnvVar                  `json:"env,omitempty"`
	VolumeMounts    []VolumeMount             `json:"volumeMounts,omitempty"`
	LivenessProbe   *Probe                    `json:"livenessProbe,omitempty"`
	ReadinessProbe  *Probe                    `json:"readinessProbe,omitempty"`
	Resources       ResourceRequirements      `json:"resources,omitempty"`
	SecurityContext *ContainerSecurityContext `json:"securityContext,omitempty"`
	// TerminationMessagePolicy FallbackToLogsOnError keeps the last log lines of
	// a crash in the pod status, where the operator reads them.
	TerminationMessagePolicy string `json:"terminationMessagePolicy,omitempty"`
}

type ContainerSecurityContext struct {
	AllowPrivilegeEscalation bool          `json:"allowPrivilegeEscalation"`
	ReadOnlyRootFilesystem   bool          `json:"readOnlyRootFilesystem,omitempty"`
	RunAsNonRoot             bool          `json:"runAsNonRoot"`
	Capabilities             *Capabilities `json:"capabilities,omitempty"`
}

type ContainerPort struct {
	Name          string `json:"name"`
	ContainerPort int32  `json:"containerPort"`
	Protocol      string `json:"protocol"`
}

type EnvVar struct {
	Name      string        `json:"name"`
	Value     string        `json:"value,omitempty"`
	ValueFrom *EnvVarSource `json:"valueFrom,omitempty"`
}

type EnvVarSource struct {
	SecretKeyRef *SecretKeySelector `json:"secretKeyRef,omitempty"`
}

type SecretKeySelector struct {
	Name     string `json:"name"`
	Key      string `json:"key"`
	Optional bool   `json:"optional,omitempty"`
}

type Probe struct {
	HTTPGet             HTTPGetAction `json:"httpGet"`
	InitialDelaySeconds int32         `json:"initialDelaySeconds"`
	PeriodSeconds       int32         `json:"periodSeconds"`
	FailureThreshold    int32         `json:"failureThreshold"`
	TimeoutSeconds      int32         `json:"timeoutSeconds,omitempty"`
}

type HTTPGetAction struct {
	Path string `json:"path"`
	Port int32  `json:"port"`
	// Scheme is HTTP unless set to HTTPS.
	Scheme string `json:"scheme,omitempty"`
}

type Volume struct {
	Name                  string                 `json:"name"`
	PersistentVolumeClaim *PVCVolumeSource       `json:"persistentVolumeClaim,omitempty"`
	EmptyDir              *EmptyDirVolumeSource  `json:"emptyDir,omitempty"`
	ConfigMap             *ConfigMapVolumeSource `json:"configMap,omitempty"`
	Projected             *ProjectedVolumeSource `json:"projected,omitempty"`
	Secret                *SecretVolumeSource    `json:"secret,omitempty"`
}

// SecretVolumeSource mounts selected keys of a Secret.
type SecretVolumeSource struct {
	SecretName string      `json:"secretName"`
	Items      []KeyToPath `json:"items,omitempty"`
}

// EmptyDirVolumeSource is a pod-lifetime scratch volume.
type EmptyDirVolumeSource struct {
	SizeLimit string `json:"sizeLimit,omitempty"`
}

// ConfigMapVolumeSource mounts selected keys of a ConfigMap.
type ConfigMapVolumeSource struct {
	Name  string      `json:"name"`
	Items []KeyToPath `json:"items,omitempty"`
}

// KeyToPath maps a ConfigMap key to a file name.
type KeyToPath struct {
	Key  string `json:"key"`
	Path string `json:"path"`
}

type PVCVolumeSource struct {
	ClaimName string `json:"claimName"`
}

type VolumeMount struct {
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
}

// Service shapes

type Service struct {
	APIVersion string      `json:"apiVersion"`
	Kind       string      `json:"kind"`
	Metadata   ObjectMeta  `json:"metadata"`
	Spec       ServiceSpec `json:"spec"`
}

type ServiceSpec struct {
	Selector map[string]string `json:"selector"`
	Ports    []ServicePort     `json:"ports"`
	Type     string            `json:"type,omitempty"`
}

type ServicePort struct {
	Name       string `json:"name"`
	Port       int32  `json:"port"`
	TargetPort int32  `json:"targetPort"`
	Protocol   string `json:"protocol"`
}

// PVC shapes

type PVC struct {
	APIVersion string     `json:"apiVersion"`
	Kind       string     `json:"kind"`
	Metadata   ObjectMeta `json:"metadata"`
	Spec       PVCSpec    `json:"spec"`
}

type PVCSpec struct {
	AccessModes      []string                `json:"accessModes"`
	StorageClassName string                  `json:"storageClassName,omitempty"`
	Resources        PVCResourceRequirements `json:"resources"`
}

type PVCResourceRequirements struct {
	Requests map[string]string `json:"requests"`
}

// OpenShift Route shapes

type Route struct {
	APIVersion string     `json:"apiVersion"`
	Kind       string     `json:"kind"`
	Metadata   ObjectMeta `json:"metadata"`
	Spec       RouteSpec  `json:"spec"`
}

type RouteSpec struct {
	To   RouteTargetReference `json:"to"`
	Port RoutePort            `json:"port"`
	TLS  *RouteTLS            `json:"tls,omitempty"`
}

type RouteTargetReference struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Weight *int32 `json:"weight,omitempty"`
}

type RoutePort struct {
	TargetPort string `json:"targetPort"`
}

type RouteTLS struct {
	Termination                   string `json:"termination"`
	InsecureEdgeTerminationPolicy string `json:"insecureEdgeTerminationPolicy,omitempty"`
}

// DeploymentWithStatus is used to read replica counts from the API.
type DeploymentWithStatus struct {
	Status struct {
		ReadyReplicas     int32 `json:"readyReplicas"`
		AvailableReplicas int32 `json:"availableReplicas"`
	} `json:"status"`
}
