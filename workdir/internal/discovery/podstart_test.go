package discovery

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

const podOwner = `"ownerReferences":[{"kind":"ReplicaSet","name":"api-5d"}]`

func podJSON(name, extraMeta, spec, status string) string {
	return `{"metadata":{"name":"` + name + `","namespace":"shop",` + podOwner + extraMeta + `},"spec":` + spec + `,"status":` + status + `}`
}

func TestPodStart_FromStatus(t *testing.T) {
	at := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	const node = `{"nodeName":"n1"}`
	tests := []struct {
		name, raw string
		want      failuremodes.PodStart
	}{
		{"pending", podJSON("p", "", `{}`, `{"phase":"Pending"}`), failuremodes.PodStart{State: failuremodes.PodPresent}},
		{"image missing", podJSON("p", "", node, `{"phase":"Pending","containerStatuses":[{"state":{"waiting":{"reason":"ErrImagePull"}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Scheduled: true, Containers: []failuremodes.ContainerStart{{}}}},
		{"running", podJSON("p", "", node, `{"phase":"Running","containerStatuses":[{"state":{"running":{"startedAt":"2026-12-22T12:00:00Z"}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Scheduled: true, Containers: []failuremodes.ContainerStart{{Running: true, At: at}}}},
		{"crash loop", podJSON("p", "", node, `{"phase":"Running","containerStatuses":[{"state":{"waiting":{"reason":"CrashLoopBackOff"}},"lastState":{"terminated":{"startedAt":"2026-12-22T12:00:00Z"}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Scheduled: true, Containers: []failuremodes.ContainerStart{{At: at}}}},
		{"stopped", podJSON("p", "", node, `{"phase":"Succeeded","containerStatuses":[{"state":{"terminated":{"startedAt":"2026-12-22T12:00:00Z"}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Scheduled: true, Containers: []failuremodes.ContainerStart{{At: at}}}},
		{"init container", podJSON("p", "", node, `{"phase":"Pending","initContainerStatuses":[{"state":{"running":{"startedAt":"2026-12-22T12:00:00Z"}}}],"containerStatuses":[{"state":{"waiting":{}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Scheduled: true, Init: []failuremodes.ContainerStart{{Running: true, At: at}}, Containers: []failuremodes.ContainerStart{{}}}},
		{"ready after restarts", podJSON("p", `,"creationTimestamp":"2026-12-22T11:00:00Z"`, node, `{"phase":"Running","containerStatuses":[{"ready":true,"restartCount":2,"state":{"running":{"startedAt":"2026-12-22T12:00:00Z"}}}]}`),
			failuremodes.PodStart{State: failuremodes.PodPresent, Created: at.Add(-time.Hour), Scheduled: true, Containers: []failuremodes.ContainerStart{{Running: true, At: at, Ready: true, Restarts: 2}}}},
		{"no phase", podJSON("p", "", node, `{}`), failuremodes.PodStart{State: failuremodes.PodUnreadable}},
		{"node lost", podJSON("p", "", node, `{"phase":"Unknown"}`), failuremodes.PodStart{State: failuremodes.PodUnreadable}},
		{"terminating", podJSON("p", `,"deletionTimestamp":"2026-12-22T12:00:00Z"`, node, `{"phase":"Running"}`), failuremodes.PodStart{State: failuremodes.PodGone}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inf := newInformerForTest(servePods(t, http.StatusOK, tt.raw))
			if _, err := inf.listPods(context.Background()); err != nil {
				t.Fatal(err)
			}
			got, want := mustJSON(t, inf.PodStart("shop", "p")), mustJSON(t, tt.want)
			if got != want {
				t.Errorf("PodStart = %s, want %s", got, want)
			}
		})
	}
}

func servePods(t *testing.T, status int, pods string) (string, *http.Client) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"metadata":{"resourceVersion":"1"},"items":[` + pods + `]}`))
	}))
	t.Cleanup(srv.Close)
	return srv.URL, srv.Client()
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	out, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// A pod missing from a complete LIST is deleted, even when its DELETED event
// was lost while the watch was down. Before any LIST, or when one is refused,
// nothing can be said.
func TestPodStart_DeletedOrUnreadable(t *testing.T) {
	pending := podJSON("old", "", `{}`, `{"phase":"Pending"}`)
	inf := newInformerForTest(servePods(t, http.StatusOK, pending))
	if got := inf.PodStart("shop", "old").State; got != failuremodes.PodUnreadable {
		t.Errorf("before the first LIST: state %v", got)
	}
	if _, err := inf.listPods(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := inf.PodStart("shop", "old").State; got != failuremodes.PodPresent {
		t.Errorf("listed pod: state %v", got)
	}
	inf.apiBase, inf.httpClient = servePods(t, http.StatusOK, "")
	if _, err := inf.listPods(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := inf.PodStart("shop", "old").State; got != failuremodes.PodGone {
		t.Errorf("pod missing from the LIST: state %v", got)
	}
	inf.apiBase, inf.httpClient = servePods(t, http.StatusForbidden, "")
	if _, err := inf.listPods(context.Background()); err == nil {
		t.Error("a refused LIST gave no error")
	}
	if got := inf.PodStart("shop", "old").State; got != failuremodes.PodUnreadable {
		t.Errorf("after a refused LIST: state %v", got)
	}
	if got := (*Informer)(nil).PodStart("shop", "old").State; got != failuremodes.PodUnreadable {
		t.Errorf("no informer: state %v", got)
	}
}
