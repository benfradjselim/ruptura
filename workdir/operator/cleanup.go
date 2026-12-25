package main

import (
	"fmt"
	"net/url"
)

// finalizer was set by operators up to 1.6.1. It kept the instance, its CRD and
// its namespace in Terminating when the operator was deleted first, so it is
// now only removed. Owner references and sweep do its work.
const finalizer = "ruptura.io/cleanup"

// hasFinalizer reports whether inst already carries our finalizer.
func hasFinalizer(inst RupturaInstance) bool {
	for _, f := range inst.Metadata.Finalizers {
		if f == finalizer {
			return true
		}
	}
	return false
}

// removeFinalizer returns a new slice with our finalizer removed.
func removeFinalizer(inst RupturaInstance) []string {
	out := make([]string, 0, len(inst.Metadata.Finalizers))
	for _, f := range inst.Metadata.Finalizers {
		if f != finalizer {
			out = append(out, f)
		}
	}
	return out
}

// cleanup deletes all resources owned by a RupturaInstance, its volume claim
// only when storage.onDelete is Delete, then removes the finalizer so the API
// server can complete the deletion.
func cleanup(c *k8sClient, inst RupturaInstance, isOCP bool) error {
	ns := inst.Metadata.Namespace
	name := inst.Metadata.Name

	if isOCP {
		if err := c.delete(fmt.Sprintf("/apis/route.openshift.io/v1/namespaces/%s/routes/%s", ns, name)); err != nil {
			return fmt.Errorf("delete Route: %w", err)
		}
		if err := c.delete(clusterRoleBindingPath(ns, name)); err != nil {
			return fmt.Errorf("delete ClusterRoleBinding: %w", err)
		}
		if err := c.delete(alertmanagerBindingPath(ns, name)); err != nil {
			return fmt.Errorf("delete Alertmanager RoleBinding: %w", err)
		}
		if err := c.delete(serviceCAConfigMapPath(ns, name)); err != nil {
			return fmt.Errorf("delete service CA ConfigMap: %w", err)
		}
	}
	if err := deleteConsole(c, ns, name, isOCP); err != nil {
		return fmt.Errorf("delete console: %w", err)
	}
	if isOCP {
		if err := deleteConsolePlugin(c, ns, name); err != nil {
			return fmt.Errorf("delete console plugin: %w", err)
		}
	}
	if err := deleteMCP(c, ns, name); err != nil {
		return fmt.Errorf("delete MCP server: %w", err)
	}
	if err := deleteAgent(c, ns, name); err != nil {
		return fmt.Errorf("delete node agent: %w", err)
	}
	if err := c.delete(readerBindingPath(ns, name)); err != nil {
		return fmt.Errorf("delete reader ClusterRoleBinding: %w", err)
	}
	if err := deleteReportAccess(c, ns, name); err != nil {
		return fmt.Errorf("delete report access: %w", err)
	}
	if err := c.delete(fmt.Sprintf("/api/v1/namespaces/%s/secrets/%s", ns, generatedSecretName(name))); err != nil {
		return fmt.Errorf("delete Secret: %w", err)
	}
	if err := c.delete(fmt.Sprintf("/apis/apps/v1/namespaces/%s/deployments/%s", ns, name)); err != nil {
		return fmt.Errorf("delete Deployment: %w", err)
	}
	if err := c.delete(fmt.Sprintf("/api/v1/namespaces/%s/services/%s", ns, name)); err != nil {
		return fmt.Errorf("delete Service: %w", err)
	}
	if inst.Spec.Storage.OnDelete == OnDeleteDelete {
		if err := c.delete(fmt.Sprintf("/api/v1/namespaces/%s/persistentvolumeclaims/%s-data", ns, name)); err != nil {
			return fmt.Errorf("delete PVC: %w", err)
		}
	}
	if err := c.delete(fmt.Sprintf("/api/v1/namespaces/%s/serviceaccounts/ruptura-instance", ns)); err != nil {
		return fmt.Errorf("delete ServiceAccount: %w", err)
	}
	if err := c.delete(leasePath(ns, name)); err != nil {
		return fmt.Errorf("delete Lease: %w", err)
	}
	return c.patchFinalizers(inst, removeFinalizer(inst))
}

// sweep removes what a deleted instance leaves outside its namespace, where the
// instance cannot be an owner. The reader binding, which every instance has,
// tells which instances existed; it goes last, so a failure is retried.
func sweep(c *k8sClient, isOCP bool) error {
	var list struct {
		Items []instanceBinding `json:"items"`
	}
	selector := url.Values{"labelSelector": {managedByLabel + "=ruptura-operator"}}
	if err := c.get("/apis/rbac.authorization.k8s.io/v1/clusterrolebindings?"+selector.Encode(), &list); err != nil {
		return fmt.Errorf("list ClusterRoleBindings: %w", err)
	}
	for _, b := range list.Items {
		ns, name, ok := b.instance()
		if !ok {
			continue
		}
		var inst RupturaInstance
		err := c.get(fmt.Sprintf("/apis/ruptura.io/v1alpha1/namespaces/%s/rupturainstances/%s", ns, name), &inst)
		if err == nil {
			continue
		}
		if !isNotFound(err) {
			return fmt.Errorf("get RupturaInstance %s/%s: %w", ns, name, err)
		}
		if err := deleteOutsideNamespace(c, ns, name, isOCP); err != nil {
			return fmt.Errorf("leftovers of %s/%s: %w", ns, name, err)
		}
		logInfo("removed the bindings of a deleted instance", "namespace", ns, "name", name)
	}
	return nil
}

// instanceBinding is the part of a ClusterRoleBinding that names its instance.
type instanceBinding struct {
	Metadata ObjectMeta `json:"metadata"`
	RoleRef  struct {
		Name string `json:"name"`
	} `json:"roleRef"`
	Subjects []struct {
		Namespace string `json:"namespace"`
	} `json:"subjects"`
}

// instance returns the instance of a reader binding made by the operator.
func (b instanceBinding) instance() (ns, name string, ok bool) {
	name = b.Metadata.Labels[instanceLabel]
	if name == "" || b.RoleRef.Name != readerRole || len(b.Subjects) != 1 {
		return "", "", false
	}
	ns = b.Subjects[0].Namespace
	return ns, name, b.Metadata.Name == readerBindingName(ns, name)
}

func deleteOutsideNamespace(c *k8sClient, ns, name string, isOCP bool) error {
	_, _, agentReader, _ := agentPaths(ns, name)
	paths := []string{agentReader}
	if isOCP {
		if err := deleteConsolePlugin(c, ns, name); err != nil {
			return fmt.Errorf("console plugin: %w", err)
		}
		paths = append(paths, clusterRoleBindingPath(ns, name), alertmanagerBindingPath(ns, name))
	}
	for _, path := range append(paths, readerBindingPath(ns, name)) {
		if err := c.delete(path); err != nil {
			return err
		}
	}
	return nil
}
