package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

const (
	// KeepReports is how many RupturaReport objects an instance keeps.
	KeepReports = 30
	// maxListEntries and maxStatusBytes keep a RupturaReport far below the
	// etcd object limit; the full report stays in engine storage.
	maxListEntries = 50
	maxStatusBytes = 256 << 10

	reportGroupPath = "/apis/ruptura.io/v1alpha1"
	labelInstance   = "ruptura.io/instance"
	labelType       = "ruptura.io/report-type"
)

// CRWriter writes reports as RupturaReport objects in the instance namespace,
// owned by the RupturaInstance, and keeps the newest KeepReports.
type CRWriter struct {
	Kube         *Kube
	Namespace    string
	InstanceName string
	InstanceUID  string
}

func (w *CRWriter) collection() string {
	return fmt.Sprintf("%s/namespaces/%s/rupturareports", reportGroupPath, w.Namespace)
}

// name is the one of the object that shows a report.
func (w *CRWriter) name(id string) string {
	return strings.ToLower(w.InstanceName + "-" + id)
}

// Write creates the RupturaReport and sets its status. An object left empty by
// a former try gets its status.
func (w *CRWriter) Write(ctx context.Context, r Report) error {
	status, err := CRStatus(r)
	if err != nil {
		return err
	}
	name := w.name(r.ID)
	object, err := w.create(ctx, name, r.Type)
	if errors.Is(err, ErrConflict) {
		object, err = w.existing(ctx, name)
	}
	if err != nil {
		return fmt.Errorf("create %s: %w", name, err)
	}
	object["status"] = status
	if err := w.Kube.Update(ctx, w.collection()+"/"+name+"/status", object, nil); err != nil {
		return fmt.Errorf("status of %s: %w", name, err)
	}
	return nil
}

func (w *CRWriter) create(ctx context.Context, name, typ string) (map[string]any, error) {
	obj := map[string]any{
		"apiVersion": "ruptura.io/v1alpha1",
		"kind":       "RupturaReport",
		"metadata": map[string]any{
			"name":      name,
			"namespace": w.Namespace,
			"labels":    map[string]string{labelInstance: w.InstanceName, labelType: typ},
		},
		"spec": map[string]any{"instanceRef": w.InstanceName, "type": typ},
	}
	if w.InstanceUID != "" {
		obj["metadata"].(map[string]any)["ownerReferences"] = []map[string]any{{
			"apiVersion": "ruptura.io/v1alpha1", "kind": "RupturaInstance",
			"name": w.InstanceName, "uid": w.InstanceUID, "controller": true,
		}}
	}
	var created map[string]any
	if err := w.Kube.Create(ctx, w.collection(), obj, &created); err != nil {
		return nil, err
	}
	return created, nil
}

// existing reads the object of a former try. One of a deleted instance of the
// same name is left alone: Kubernetes removes it.
func (w *CRWriter) existing(ctx context.Context, name string) (map[string]any, error) {
	path := w.collection() + "/" + name
	var known writtenReport
	if err := w.Kube.Get(ctx, path, &known); err != nil {
		return nil, err
	}
	if !w.owns(known) {
		return nil, fmt.Errorf("%s belongs to another instance", name)
	}
	var object map[string]any
	if err := w.Kube.Get(ctx, path, &object); err != nil {
		return nil, err
	}
	return object, nil
}

// CRStatus is the status of a RupturaReport: the report with every list cut
// to its first entries, cut further while it is above maxStatusBytes.
func CRStatus(r Report) (map[string]any, error) {
	for limit := maxListEntries; limit >= 1; limit /= 2 {
		cut, truncated := truncate(r, limit)
		data, err := json.Marshal(cut)
		if err != nil {
			return nil, fmt.Errorf("audit: encode status: %w", err)
		}
		if len(data) > maxStatusBytes && limit > 1 {
			continue
		}
		var status map[string]any
		if err := json.Unmarshal(data, &status); err != nil {
			return nil, fmt.Errorf("audit: decode status: %w", err)
		}
		delete(status, "id")
		delete(status, "type")
		status["truncated"] = truncated
		status["fullReport"] = "/api/v2/audit/reports/" + r.ID
		return status, nil
	}
	return nil, fmt.Errorf("audit: status of %s does not fit", r.ID)
}

func truncate(r Report, limit int) (Report, bool) {
	truncated := false
	cutRisks := func(in []Risk) []Risk {
		if len(in) > limit {
			truncated = true
			return in[:limit]
		}
		return in
	}
	cutKeys := func(in []string) []string {
		if len(in) > limit {
			truncated = true
			return in[:limit]
		}
		return in
	}
	r.Risks, r.Findings = cutRisks(r.Risks), cutRisks(r.Findings)
	if len(r.Ongoing) > limit {
		r.Ongoing, truncated = r.Ongoing[:limit], true
	}
	if len(r.Outcomes.Items) > limit {
		r.Outcomes.Items, truncated = r.Outcomes.Items[:limit], true
	}
	if len(r.Incidents.Items) > limit {
		r.Incidents.Items, truncated = r.Incidents.Items[:limit], true
	}
	if len(r.Ruptura.Incidents) > limit {
		r.Ruptura.Incidents, truncated = r.Ruptura.Incidents[:limit], true
	}
	r.Platform.Items = cutRisks(r.Platform.Items)
	r.Ruptura.Risks, r.Ruptura.Findings = cutRisks(r.Ruptura.Risks), cutRisks(r.Ruptura.Findings)
	if len(r.Ruptura.Ongoing) > limit {
		r.Ruptura.Ongoing, truncated = r.Ruptura.Ongoing[:limit], true
	}
	r.Changes.New, r.Changes.Resolved = cutKeys(r.Changes.New), cutKeys(r.Changes.Resolved)
	r.Changes.StillOpen, r.Changes.Calibrated = cutKeys(r.Changes.StillOpen), cutKeys(r.Changes.Calibrated)
	return r, truncated
}

// writtenReport is what identifies a RupturaReport, and the field that every
// status has.
type writtenReport struct {
	Metadata struct {
		Name              string `json:"name"`
		CreationTimestamp string `json:"creationTimestamp"`
		OwnerReferences   []struct {
			UID string `json:"uid"`
		} `json:"ownerReferences"`
	} `json:"metadata"`
	Status struct {
		GeneratedAt string `json:"generatedAt"`
	} `json:"status"`
}

// list returns the reports that carry the name of the instance.
func (w *CRWriter) list(ctx context.Context) ([]writtenReport, error) {
	var list struct {
		Items []writtenReport `json:"items"`
	}
	path := w.collection() + "?labelSelector=" + url.QueryEscape(labelInstance+"="+w.InstanceName)
	if err := w.Kube.Get(ctx, path, &list); err != nil {
		return nil, fmt.Errorf("list reports: %w", err)
	}
	return list.Items, nil
}

// owns reports whether this instance wrote the report. Those of a deleted
// instance of the same name do not count: Kubernetes removes them.
func (w *CRWriter) owns(r writtenReport) bool {
	if w.InstanceUID == "" {
		return true
	}
	for _, o := range r.Metadata.OwnerReferences {
		if o.UID == w.InstanceUID {
			return true
		}
	}
	return false
}

// Reports lists the RupturaReports of this instance.
func (w *CRWriter) Reports(ctx context.Context) ([]Published, error) {
	reports, err := w.list(ctx)
	if err != nil {
		return nil, err
	}
	var out []Published
	for _, r := range reports {
		id, ok := strings.CutPrefix(r.Metadata.Name, w.name(""))
		if ok && w.owns(r) {
			out = append(out, Published{ID: id, Empty: r.Status.GeneratedAt == ""})
		}
	}
	return out, nil
}

// Delete removes the RupturaReport of a report.
func (w *CRWriter) Delete(ctx context.Context, id string) error {
	name := w.name(id)
	if err := w.Kube.Delete(ctx, w.collection()+"/"+name); err != nil {
		return fmt.Errorf("delete %s: %w", name, err)
	}
	return nil
}

// Prune deletes the oldest RupturaReports, above KeepReports.
func (w *CRWriter) Prune(ctx context.Context) error {
	type item struct{ name, created string }
	var items []item
	reports, err := w.list(ctx)
	if err != nil {
		return err
	}
	for _, i := range reports {
		items = append(items, item{i.Metadata.Name, i.Metadata.CreationTimestamp})
	}
	if len(items) <= KeepReports {
		return nil
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].created != items[j].created {
			return items[i].created < items[j].created
		}
		return items[i].name < items[j].name
	})
	for _, old := range items[:len(items)-KeepReports] {
		if err := w.Kube.Delete(ctx, w.collection()+"/"+old.name); err != nil {
			return fmt.Errorf("delete %s: %w", old.name, err)
		}
	}
	return nil
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw
	}
	u.User = nil
	return u.String()
}
