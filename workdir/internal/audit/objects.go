package audit

import (
	"sort"
	"strconv"
	"strings"
)

// API paths of the objects the audit reads. Every one is get/list only.
var objectPaths = map[string]string{
	"nodes":                "/api/v1/nodes",
	"pods":                 "/api/v1/pods",
	"namespaces":           "/api/v1/namespaces",
	"resourcequotas":       "/api/v1/resourcequotas",
	"limitranges":          "/api/v1/limitranges",
	"poddisruptionbudgets": "/apis/policy/v1/poddisruptionbudgets",
	"deployments":          "/apis/apps/v1/deployments",
	"statefulsets":         "/apis/apps/v1/statefulsets",
	"daemonsets":           "/apis/apps/v1/daemonsets",
}

// ownerOf returns the workload behind the owner of a pod: the Deployment of a
// ReplicaSet, which keeps its kind, and the CronJob of a scheduled Job. A pod
// owned by its node, a static pod, is its own workload.
func ownerOf(kind, name string) (workload, workloadKind string) {
	i := strings.LastIndex(name, "-")
	switch {
	case kind == "Node":
		return "", ""
	case kind == "ReplicaSet" && i > 0:
		return name[:i], kind
	case kind == "Job" && i > 0 && isCronStamp(name[i+1:]):
		return name[:i], "CronJob"
	}
	return name, kind
}

// isCronStamp reports whether a Job suffix is the one a CronJob adds: the
// scheduled time in minutes, eight digits or more.
func isCronStamp(suffix string) bool {
	const minDigits = 8
	return len(suffix) >= minDigits && strings.Trim(suffix, "0123456789") == ""
}

var quantitySuffixes = []struct {
	suffix string
	factor float64
}{
	{"Ki", 1 << 10}, {"Mi", 1 << 20}, {"Gi", 1 << 30}, {"Ti", 1 << 40}, {"Pi", 1 << 50}, {"Ei", 1 << 60},
	{"n", 1e-9}, {"u", 1e-6}, {"m", 1e-3}, {"k", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12}, {"P", 1e15}, {"E", 1e18},
}

// quantity parses a Kubernetes resource quantity; an empty or bad value is 0.
func quantity(s string) float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	for _, q := range quantitySuffixes {
		if strings.HasSuffix(s, q.suffix) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(s, q.suffix), 64)
			if err != nil {
				return 0
			}
			return v * q.factor
		}
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return v
}

const (
	gib = 1 << 30
	mib = 1 << 20
)

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
