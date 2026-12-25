package main

import (
	"fmt"
	"log"
	"net/url"
	"strconv"
	"time"
)

const (
	// reportInstanceLabel is the label the engine puts on its reports.
	reportInstanceLabel = "ruptura.io/instance"
	// reportPage keeps the memory low: a report can weigh 256 KiB.
	reportPage = 5
	// reportGrace is the time the engine has to fill a report it created.
	reportGrace = time.Minute
)

// The engine writes its reliability audit as RupturaReport objects in its own
// namespace. This Role is the only write access it has in the cluster.

func reportsRoleName(name string) string { return fmt.Sprintf("ruptura-%s-reports", name) }

func reportsRolePath(ns, name string) string {
	return fmt.Sprintf("/apis/rbac.authorization.k8s.io/v1/namespaces/%s/roles/%s", ns, reportsRoleName(name))
}

func reportsBindingPath(ns, name string) string {
	return fmt.Sprintf("/apis/rbac.authorization.k8s.io/v1/namespaces/%s/rolebindings/%s", ns, reportsRoleName(name))
}

// reconcileReportAccess lets the instance service account create, update and
// prune RupturaReport objects in the instance namespace, and nothing else.
func reconcileReportAccess(c *k8sClient, ns, name string, labels map[string]string) error {
	role := map[string]interface{}{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "Role",
		"metadata":   map[string]interface{}{"name": reportsRoleName(name), "namespace": ns, "labels": labels},
		"rules": []interface{}{map[string]interface{}{
			"apiGroups": []string{"ruptura.io"},
			"resources": []string{"rupturareports", "rupturareports/status"},
			"verbs":     []string{"get", "list", "create", "update", "delete"},
		}},
	}
	if err := c.apply(reportsRolePath(ns, name), role); err != nil {
		return fmt.Errorf("reports Role: %w", err)
	}
	binding := map[string]interface{}{
		"apiVersion": "rbac.authorization.k8s.io/v1",
		"kind":       "RoleBinding",
		"metadata":   map[string]interface{}{"name": reportsRoleName(name), "namespace": ns, "labels": labels},
		"roleRef":    map[string]interface{}{"apiGroup": "rbac.authorization.k8s.io", "kind": "Role", "name": reportsRoleName(name)},
		"subjects": []interface{}{map[string]interface{}{
			"kind": "ServiceAccount", "name": instanceServiceAccount, "namespace": ns,
		}},
	}
	if err := c.apply(reportsBindingPath(ns, name), binding); err != nil {
		return fmt.Errorf("reports RoleBinding: %w", err)
	}
	return nil
}

func deleteReportAccess(c *k8sClient, ns, name string) error {
	if err := c.delete(reportsBindingPath(ns, name)); err != nil {
		return fmt.Errorf("reports RoleBinding: %w", err)
	}
	if err := c.delete(reportsRolePath(ns, name)); err != nil {
		return fmt.Errorf("reports Role: %w", err)
	}
	return nil
}

// instanceEnv names the instance so the engine can own its reports.
func instanceEnv(name, uid string) []EnvVar {
	env := []EnvVar{{Name: "RUPTURA_INSTANCE_NAME", Value: name}}
	if uid != "" {
		env = append(env, EnvVar{Name: "RUPTURA_INSTANCE_UID", Value: uid})
	}
	return env
}

// reportInfo is what tells an empty RupturaReport from a written one.
type reportInfo struct {
	Metadata struct {
		Name              string    `json:"name"`
		CreationTimestamp time.Time `json:"creationTimestamp"`
	} `json:"metadata"`
	Status struct {
		GeneratedAt string `json:"generatedAt"`
	} `json:"status"`
}

// emptyReportNote names a RupturaReport the engine created and could not fill,
// empty when there is none.
func emptyReportNote(c *k8sClient, ns, name string, now time.Time) string {
	next := ""
	for {
		var page struct {
			Metadata struct {
				Continue string `json:"continue"`
			} `json:"metadata"`
			Items []reportInfo `json:"items"`
		}
		query := url.Values{"labelSelector": {reportInstanceLabel + "=" + name}, "limit": {strconv.Itoa(reportPage)}}
		if next != "" {
			query.Set("continue", next)
		}
		if err := c.get(fmt.Sprintf("/apis/ruptura.io/v1alpha1/namespaces/%s/rupturareports?%s", ns, query.Encode()), &page); err != nil {
			log.Printf("RupturaInstance %s/%s: reports not readable: %v", ns, name, err)
			return ""
		}
		for _, r := range page.Items {
			if r.Status.GeneratedAt == "" && now.Sub(r.Metadata.CreationTimestamp) > reportGrace {
				return fmt.Sprintf("RupturaReport %s has no content: the engine could not write it and tries again at each pass, see its logs", r.Metadata.Name)
			}
		}
		if next = page.Metadata.Continue; next == "" {
			return ""
		}
	}
}
