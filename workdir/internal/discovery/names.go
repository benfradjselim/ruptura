package discovery

import "strings"

// NamedAfter reports whether an object carries the name its controller gives
// to the ReplicaSets, Jobs and pods it creates. The whole name is read:
// api-gateway-7d9f belongs to api-gateway, not to api.
func NamedAfter(kind, workload, objectKind, object string) bool {
	suffix, ok := strings.CutPrefix(object, workload+"-")
	if !ok {
		return false
	}
	switch objectKind {
	case "Pod":
		return isPodSuffix(kind, suffix)
	case "ReplicaSet":
		return kind == "Deployment" && isRSOwnedBy(object, workload)
	case "Job":
		return kind == "CronJob" && isDigits(suffix)
	}
	return false
}

// isPodSuffix reports whether a pod of this kind of workload may end so, after
// the name of the workload and a dash.
func isPodSuffix(kind, suffix string) bool {
	first, second, two := strings.Cut(suffix, "-")
	if first == "" || strings.Contains(second, "-") || (two && second == "") {
		return false
	}
	switch kind {
	case "Deployment":
		return two
	case "StatefulSet":
		return !two && isDigits(first)
	case "DaemonSet", "ReplicaSet":
		return !two
	case "Job":
		return !two || isDigits(first)
	case "CronJob":
		return two && isDigits(first)
	}
	return false
}
