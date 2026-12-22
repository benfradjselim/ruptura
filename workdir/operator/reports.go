package main

import "fmt"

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
