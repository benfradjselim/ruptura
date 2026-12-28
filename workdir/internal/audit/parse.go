package audit

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

type meta struct {
	Name            string            `json:"name"`
	Namespace       string            `json:"namespace"`
	Created         time.Time         `json:"creationTimestamp"`
	Labels          map[string]string `json:"labels"`
	Annotations     map[string]string `json:"annotations"`
	OwnerReferences []struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
	} `json:"ownerReferences"`
}

type resources struct {
	Limits   map[string]string `json:"limits"`
	Requests map[string]string `json:"requests"`
}

type rawPod struct {
	Metadata meta `json:"metadata"`
	Spec     struct {
		NodeName   string `json:"nodeName"`
		Containers []struct {
			Name      string    `json:"name"`
			Resources resources `json:"resources"`
		} `json:"containers"`
	} `json:"spec"`
	Status struct {
		Phase             string `json:"phase"`
		QOSClass          string `json:"qosClass"`
		ContainerStatuses []struct {
			Name         string `json:"name"`
			RestartCount int    `json:"restartCount"`
			State        struct {
				Waiting *struct {
					Reason string `json:"reason"`
				} `json:"waiting"`
				Terminated *rawTermination `json:"terminated"`
			} `json:"state"`
			LastState struct {
				Terminated *rawTermination `json:"terminated"`
			} `json:"lastState"`
		} `json:"containerStatuses"`
	} `json:"status"`
}

type rawTermination struct {
	Reason     string    `json:"reason"`
	FinishedAt time.Time `json:"finishedAt"`
}

func parsePod(raw json.RawMessage) (Pod, error) {
	var r rawPod
	if err := json.Unmarshal(raw, &r); err != nil {
		return Pod{}, fmt.Errorf("audit: pod: %w", err)
	}
	p := Pod{Namespace: r.Metadata.Namespace, Name: r.Metadata.Name, Node: r.Spec.NodeName, Phase: r.Status.Phase, QoS: r.Status.QOSClass, Created: r.Metadata.Created}
	if len(r.Metadata.OwnerReferences) > 0 {
		owner := r.Metadata.OwnerReferences[0]
		p.Owner, p.OwnerKind = ownerOf(owner.Kind, owner.Name)
	}
	statuses := map[string]int{}
	for i, s := range r.Status.ContainerStatuses {
		statuses[s.Name] = i
	}
	for _, c := range r.Spec.Containers {
		ct := Container{
			Name:       c.Name,
			MemLimit:   quantity(c.Resources.Limits["memory"]),
			MemRequest: quantity(c.Resources.Requests["memory"]),
			CPURequest: quantity(c.Resources.Requests["cpu"]),
		}
		if i, ok := statuses[c.Name]; ok {
			s := r.Status.ContainerStatuses[i]
			ct.Restarts = s.RestartCount
			if s.State.Waiting != nil {
				ct.Waiting = s.State.Waiting.Reason
			}
			if t := s.State.Terminated; t != nil && t.Reason != reasonCompleted {
				ct.StoppedReason, ct.StoppedAt = t.Reason, t.FinishedAt
			}
			if t := s.LastState.Terminated; t != nil {
				ct.LastReason, ct.LastEndedAt = t.Reason, t.FinishedAt
			}
		}
		p.Containers = append(p.Containers, ct)
	}
	return p, nil
}

func parseNode(raw json.RawMessage) (Node, error) {
	var r struct {
		Metadata meta `json:"metadata"`
		Spec     struct {
			Unschedulable bool `json:"unschedulable"`
		} `json:"spec"`
		Status struct {
			Allocatable map[string]string `json:"allocatable"`
			Addresses   []struct {
				Address string `json:"address"`
			} `json:"addresses"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Node{}, fmt.Errorf("audit: node: %w", err)
	}
	n := Node{Name: r.Metadata.Name, AllocMem: quantity(r.Status.Allocatable["memory"]), AllocCPU: quantity(r.Status.Allocatable["cpu"]), Unschedulable: r.Spec.Unschedulable}
	for _, a := range r.Status.Addresses {
		n.Addresses = append(n.Addresses, a.Address)
	}
	return n, nil
}

func parseQuota(raw json.RawMessage) (Quota, error) {
	var r struct {
		Metadata meta `json:"metadata"`
		Status   struct {
			Hard map[string]string `json:"hard"`
			Used map[string]string `json:"used"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return Quota{}, fmt.Errorf("audit: quota: %w", err)
	}
	q := Quota{Namespace: r.Metadata.Namespace, Name: r.Metadata.Name, Hard: map[string]float64{}, Used: map[string]float64{}}
	for k, v := range r.Status.Hard {
		q.Hard[k] = quantity(v)
	}
	for k, v := range r.Status.Used {
		q.Used[k] = quantity(v)
	}
	return q, nil
}

func parsePDB(raw json.RawMessage) (PDB, error) {
	var r struct {
		Metadata meta `json:"metadata"`
		Spec     struct {
			MinAvailable   json.RawMessage `json:"minAvailable"`
			MaxUnavailable json.RawMessage `json:"maxUnavailable"`
		} `json:"spec"`
		Status struct {
			ExpectedPods       int `json:"expectedPods"`
			CurrentHealthy     int `json:"currentHealthy"`
			DisruptionsAllowed int `json:"disruptionsAllowed"`
		} `json:"status"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return PDB{}, fmt.Errorf("audit: pdb: %w", err)
	}
	return PDB{
		Namespace: r.Metadata.Namespace, Name: r.Metadata.Name,
		MinAvailable: intOrString(r.Spec.MinAvailable), MaxUnavailable: intOrString(r.Spec.MaxUnavailable),
		ExpectedPods: r.Status.ExpectedPods, CurrentHealthy: r.Status.CurrentHealthy, DisruptionsAllowed: r.Status.DisruptionsAllowed,
	}, nil
}

func intOrString(raw json.RawMessage) string {
	return strings.Trim(string(raw), `"`)
}

func parseMeta(raw json.RawMessage) (meta, error) {
	var r struct {
		Metadata meta `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return meta{}, fmt.Errorf("audit: object: %w", err)
	}
	return r.Metadata, nil
}
