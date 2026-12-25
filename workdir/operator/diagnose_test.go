package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func waitingPod(reason, message, lastLog string) podInfo {
	var p podInfo
	p.Status.Phase = "Running"
	cs := containerStatus{Name: "ruptura"}
	cs.State.Waiting = &stateDetail{Reason: reason, Message: message}
	if lastLog != "" {
		cs.LastState.Terminated = &stateDetail{Reason: "Error", Message: lastLog, ExitCode: 1}
	}
	p.Status.ContainerStatuses = []containerStatus{cs}
	return p
}

func unschedulablePod(message string) podInfo {
	var p podInfo
	p.Status.Phase = "Pending"
	p.Status.Conditions = []condition{{Type: "PodScheduled", Status: "False", Reason: "Unschedulable", Message: message}}
	return p
}

func TestExplainNotReady(t *testing.T) {
	crashLog := "ts=1 level=info msg=starting\nts=2 level=error msg=\"server error\" err=\"open badger: permission denied\"\n"
	cases := []struct {
		name      string
		pods      []podInfo
		pvcPhase  string
		depFailed string
		want      []string
	}{
		{"crash loop shows the last log line", []podInfo{waitingPod("CrashLoopBackOff", "back-off 40s", crashLog)}, "Bound", "",
			[]string{"CrashLoopBackOff", "exit code 1", "open badger: permission denied"}},
		{"image pull names the reason and message", []podInfo{waitingPod("ImagePullBackOff", "Back-off pulling image \"docker.io/x\"", "")}, "Bound", "",
			[]string{"ImagePullBackOff", "Back-off pulling image"}},
		{"unschedulable pod gives the scheduler message", []podInfo{unschedulablePod("didn't find available persistent volumes to bind")}, "Pending", "",
			[]string{"cannot be scheduled", "persistent volumes"}},
		{"unbound claim without pod", nil, "Pending", "",
			[]string{"volume claim ruptura-data is Pending"}},
		{"pod refused by admission", nil, "Bound", "pods \"ruptura-1\" is forbidden: unable to validate against any security context constraint",
			[]string{"not created", "security context constraint"}},
		{"nothing known yet", nil, "Bound", "", []string{"no engine pod yet"}},
		{"container creating is not a failure", []podInfo{waitingPod("ContainerCreating", "", "")}, "Bound", "", []string{"starting"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := explainNotReady("ruptura", c.pods, c.pvcPhase, c.depFailed)
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("explainNotReady() = %q, want it to contain %q", got, w)
				}
			}
		})
	}
}

func TestExplainNotReady_BoundsLongMessages(t *testing.T) {
	got := explainNotReady("ruptura", []podInfo{waitingPod("CrashLoopBackOff", "", strings.Repeat("x", 2000))}, "Bound", "")
	if len(got) > maxReasonLength+100 {
		t.Errorf("message length %d, want it bounded near %d", len(got), maxReasonLength)
	}
}

func TestUpdateStatus_ExplainsPending(t *testing.T) {
	var patched map[string]RupturaInstanceStatus
	pods := map[string][]podInfo{"items": {unschedulablePod("0/1 nodes are available: didn't find available persistent volumes to bind")}}
	c := fakeServer(t, map[string]http.HandlerFunc{
		"/api/v1/namespaces/ns/pods": func(w http.ResponseWriter, r *http.Request) {
			if got := r.URL.Query().Get("labelSelector"); got != instanceLabel+"=ri" {
				t.Errorf("labelSelector = %q", got)
			}
			_ = json.NewEncoder(w).Encode(pods)
		},
		"/api/v1/namespaces/ns/persistentvolumeclaims/ri-data": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"status":{"phase":"Pending"}}`))
		},
		"/apis/ruptura.io/v1alpha1/namespaces/ns/rupturainstances/ri/status": func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&patched)
			_, _ = w.Write([]byte(`{}`))
		},
	})
	if err := updateStatus(c, makeInstance("ri", "ns"), ""); err != nil {
		t.Fatal(err)
	}
	st := patched["status"]
	if st.Phase != "Pending" || !strings.Contains(st.Message, "persistent volumes") || st.Operator != c.ns {
		t.Errorf("status = %+v", st)
	}
}

func TestUpdateStatus_RunningClearsMessage(t *testing.T) {
	var raw map[string]map[string]interface{}
	c := fakeServer(t, map[string]http.HandlerFunc{
		"/apis/apps/v1/namespaces/ns/deployments/ri": func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"status":{"readyReplicas":1,"availableReplicas":1}}`))
		},
		"/apis/ruptura.io/v1alpha1/namespaces/ns/rupturainstances/ri/status": func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewDecoder(r.Body).Decode(&raw)
			_, _ = w.Write([]byte(`{}`))
		},
	})
	if err := updateStatus(c, makeInstance("ri", "ns"), ""); err != nil {
		t.Fatal(err)
	}
	msg, present := raw["status"]["message"]
	if raw["status"]["phase"] != "Running" || !present || msg != "" {
		t.Errorf("status = %+v, want Running with an empty message that clears an old one", raw["status"])
	}
}

// A RupturaReport without content is said in the status, once the engine has
// had the time to fill the one it has just created.
func TestUpdateStatus_SaysAReportWithoutContent(t *testing.T) {
	const filled, empty = `"status":{"generatedAt":"2026-12-16T12:00:00Z"}`, `"status":{}`
	tests := []struct {
		name, report, note, want string
		age                      time.Duration
	}{
		{"filled", filled, "", "", time.Hour},
		{"empty", empty, "", "RupturaReport ri-daily has no content", time.Hour},
		{"just created", empty, "", "", time.Second},
		{"next to another note", empty, "plugin left to a/b", "plugin left to a/b; RupturaReport ri-daily has no content", time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var patched map[string]RupturaInstanceStatus
			c := fakeServer(t, map[string]http.HandlerFunc{
				"/apis/apps/v1/namespaces/ns/deployments/ri": func(w http.ResponseWriter, r *http.Request) {
					_, _ = w.Write([]byte(`{"status":{"readyReplicas":1}}`))
				},
				"/apis/ruptura.io/v1alpha1/namespaces/ns/rupturareports": func(w http.ResponseWriter, r *http.Request) {
					if got := r.URL.Query().Get("labelSelector"); got != reportInstanceLabel+"=ri" {
						t.Errorf("labelSelector = %q", got)
					}
					created := time.Now().Add(-tt.age).UTC().Format(time.RFC3339)
					_, _ = fmt.Fprintf(w, `{"items":[{"metadata":{"name":"ri-daily","creationTimestamp":%q},%s}]}`, created, tt.report)
				},
				"/apis/ruptura.io/v1alpha1/namespaces/ns/rupturainstances/ri/status": func(w http.ResponseWriter, r *http.Request) {
					_ = json.NewDecoder(r.Body).Decode(&patched)
					_, _ = w.Write([]byte(`{}`))
				},
			})
			if err := updateStatus(c, makeInstance("ri", "ns"), tt.note); err != nil {
				t.Fatal(err)
			}
			if st := patched["status"]; st.Phase != "Running" || !strings.HasPrefix(st.Message, tt.want) || (tt.want == "" && st.Message != "") {
				t.Errorf("status = %+v, want message %q", st, tt.want)
			}
		})
	}
}
