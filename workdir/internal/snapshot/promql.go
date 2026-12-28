package snapshot

import (
	"regexp"
	"sort"
	"strings"
)

// labelValue keeps PromQL string literals safe: label values from Kubernetes
// names never hold quotes or backslashes, anything else is refused.
var labelValue = regexp.MustCompile(`^[A-Za-z0-9._:/@-]+$`)

// restrict narrows the results of q to the series whose labels have the given
// values, with plain PromQL: q and on(labels) a one-sample vector carrying
// those values. ok is false when a value is not a plain name.
func restrict(q string, labels map[string]string) (string, bool) {
	names := make([]string, 0, len(labels))
	for name := range labels {
		names = append(names, name)
	}
	sort.Strings(names)
	selector := "vector(1)"
	for _, name := range names {
		if !labelValue.MatchString(labels[name]) {
			return "", false
		}
		selector = `label_replace(` + selector + `, "` + name + `", "` + labels[name] + `", "", "")`
	}
	return "(" + q + ") and on(" + strings.Join(names, ",") + ") " + selector, true
}

// podsOf narrows q, a query by namespace and pod, to the pods of a workload:
// those created by it, or by a ReplicaSet of a Deployment.
func podsOf(q, namespace, kind, name string) (string, bool) {
	if !labelValue.MatchString(namespace) || !labelValue.MatchString(name) {
		return "", false
	}
	// A dot is the only regexp character a Kubernetes name holds; in a PromQL
	// string the backslash is itself escaped.
	creator := strings.ReplaceAll(name, ".", `\\.`)
	createdBy := ""
	if kind == "Deployment" {
		creator += "-[a-z0-9]+"
		createdBy = `,created_by_kind="ReplicaSet"`
	}
	return "(" + q + `) and on(namespace,pod) kube_pod_info{namespace="` + namespace + `",created_by_name=~"` + creator + `"` + createdBy + `}`, true
}
