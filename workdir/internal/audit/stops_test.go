package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

// accelLeak is the pod of the 22 December report: Kubernetes counted 301
// restarts, the restart history had 299 of them.
func accelLeak(created time.Time, lastEnd time.Time) string {
	return fmt.Sprintf(`[{"metadata":{"name":"accel-1","namespace":"shop","creationTimestamp":%q,"ownerReferences":[{"kind":"ReplicaSet","name":"accel-leak-7d9f"}]},
	  "spec":{"nodeName":"n1","containers":[{"name":"app","resources":{"limits":{"memory":"64Mi"}}}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"app","restartCount":301,"state":{},"lastState":{"terminated":{"reason":"OOMKilled","finishedAt":%q}}}]}}]`,
		created.Format(time.RFC3339), lastEnd.Format(time.RFC3339))
}

func TestOneNumberPerWorkload(t *testing.T) {
	lastEnd := now.Add(-7 * time.Minute)
	api := newFakeAPI()
	api.lists["/api/v1/pods"] = accelLeak(now.Add(-40*time.Hour), lastEnd)
	srv := httptest.NewServer(api)
	defer srv.Close()
	prom := restartsProm(48*time.Hour, increments("accel-1", "OOMKilled", 299, now.Add(-5*time.Minute)))
	r := &Runner{Kube: NewKube(srv.URL, "t", srv.Client()), Prom: prom, Store: newMemStore(), Log: nopLog{},
		Now: func() time.Time { return now }, ledger: NewLedger(), written: map[string]*Report{}, pending: map[string][]Outcome{},
		discovery: Discovery{Has: map[string]bool{seriesRestarts: true}}}

	r.Pass(context.Background())

	report, _ := r.Latest()
	if len(report.Incidents.Items) != 1 || len(report.Ongoing) != 1 {
		t.Fatalf("incidents %+v, ongoing %+v", report.Incidents.Items, report.Ongoing)
	}
	if i := report.Incidents.Items[0]; i.Count != 301 || !i.Last.Equal(lastEnd) {
		t.Errorf("incident counts %d, last %s", i.Count, i.Last)
	}
	if got, want := report.Ongoing[0].Evidence[0], "OOMKilled again 7 minutes ago, 301 stops of the workload in 2 days"; got != want {
		t.Errorf("evidence = %q, want %q", got, want)
	}
}

func TestStopsOfThePeriod(t *testing.T) {
	older, younger := now.Add(-30*24*time.Hour), now.Add(-24*time.Hour)
	tests := []struct {
		name    string
		created time.Time
		ct      Container
		seen    []sources.RangeSeries
		before  float64 // counter at the start of the period, none when negative
		typ     string
		want    int
	}{
		{"pod born in the period: the counter", younger, Container{Restarts: 12, LastReason: "OOMKilled"},
			[]sources.RangeSeries{increments("web-1", "OOMKilled", 5, now.Add(-2*time.Hour))}, -1, IncidentOOM, 12},
		{"older pod: the counter less its start", older, Container{Restarts: 13750, LastReason: "Error"},
			[]sources.RangeSeries{increments("web-1", "Error", 3800, now.Add(-2*time.Hour))}, 9932, IncidentCrash, 3818},
		{"start unknown: the history and the stop after it", older, Container{Restarts: 13750, LastReason: "Error"},
			[]sources.RangeSeries{increments("web-1", "Error", 3800, now.Add(-2*time.Hour))}, -1, IncidentCrash, 3801},
		{"other reasons are not counted twice", younger, Container{Restarts: 9, LastReason: "OOMKilled"},
			[]sources.RangeSeries{increments("web-1", "Error", 4, now.Add(-3*time.Hour)), increments("web-1", "OOMKilled", 4, now.Add(-2*time.Hour))}, -1, IncidentOOM, 5},
		{"a stop not restarted yet", younger, Container{Restarts: 0, LastReason: "Error"}, nil, -1, IncidentCrash, 1},
		{"reason missing in the history", younger, Container{Restarts: 3, LastReason: "OOMKilled"},
			[]sources.RangeSeries{increments("web-1", "", 3, now.Add(-time.Hour))}, -1, IncidentOOM, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pod := ownedPod("web-1", "web")
			pod.Created, tt.ct.Name, tt.ct.LastEndedAt = tt.created, "app", now.Add(-time.Hour)
			pod.Containers = []Container{tt.ct}
			prom := restartsProm(6*24*time.Hour, tt.seen...)
			if tt.before >= 0 {
				prom.baseline = []sources.RangeSeries{increments("web-1", "", tt.before, now.Add(-6*24*time.Hour+time.Hour))}
			}

			h, gaps := new(incidentLog).read(context.Background(), prom, true, Cluster{Now: now, Pods: []Pod{pod}})

			got := h.stops().of("shop/web", tt.typ)
			if len(gaps) != 0 || got.count != tt.want || !got.last.Equal(now.Add(-time.Hour)) {
				t.Errorf("gaps %v, %d stops, last %s; want %d", gaps, got.count, got.last, tt.want)
			}
		})
	}
}

func TestUnreadStartOfThePeriodIsSaid(t *testing.T) {
	pod := ownedPod("web-1", "web")
	pod.Created = now.Add(-30 * 24 * time.Hour)
	pod.Containers = []Container{{Name: "app", Restarts: 50, LastReason: "Error", LastEndedAt: now.Add(-time.Hour)}}
	prom := restartsProm(6*24*time.Hour, increments("web-1", "Error", 4, now.Add(-time.Hour)))
	prom.baselineErr = errors.New("query timed out")

	h, gaps := new(incidentLog).read(context.Background(), prom, true, Cluster{Now: now, Pods: []Pod{pod}})

	if len(gaps) != 1 || !strings.Contains(gaps[0].Reason, "query timed out") {
		t.Errorf("gaps = %v", gaps)
	}
	if got := h.stops().of("shop/web", IncidentCrash); got.count != 4 {
		t.Errorf("stops = %d, want the 4 of the history", got.count)
	}
}

// cart is the workload of the kind test: it was killed three times before
// Prometheus, installed after it, had a restart history.
func cart(lastEnd time.Time, state string) string {
	return fmt.Sprintf(`[{"metadata":{"name":"cart-1","namespace":"shop","creationTimestamp":%q,"ownerReferences":[{"kind":"ReplicaSet","name":"cart-7d9f"}]},
	  "spec":{"nodeName":"n1","containers":[{"name":"app","resources":{"limits":{"memory":"32Mi"}}}]},
	  "status":{"phase":"Running","containerStatuses":[{"name":"app","restartCount":3,"state":%s,"lastState":{"terminated":{"reason":"OOMKilled","finishedAt":%q}}}]}}]`,
		now.Add(-5*time.Minute).Format(time.RFC3339), state, lastEnd.Format(time.RFC3339))
}

func TestAStopKubernetesShowsIsAlwaysAnIncident(t *testing.T) {
	before, within := now.Add(-2*time.Minute), now.Add(-30*time.Second)
	tests := []struct {
		name    string
		depth   time.Duration
		lastEnd time.Time
		earlier int
	}{
		{"no restart history", 0, before, 0},
		{"stopped before the history", time.Minute, before, 3},
		{"stopped before and in the history", time.Minute, within, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pods := podsOf(t, cart(tt.lastEnd, `{"waiting":{"reason":"CrashLoopBackOff"}}`))
			prom := restartsProm(tt.depth)
			prom.baseline = []sources.RangeSeries{{Labels: map[string]string{"namespace": "shop", "pod": "cart-1", "container": "app"}, Points: []sources.Point{{T: float64(now.Unix()), V: 3}}}}

			h, _ := new(incidentLog).read(context.Background(), prom, tt.depth > 0, Cluster{Now: now, Pods: pods})
			got := newIncidents(h, nil)

			if len(got.Items) != 1 {
				t.Fatalf("incidents = %+v, want one", got.Items)
			}
			i := got.Items[0]
			if i.Workload != "shop/cart" || i.Type != IncidentOOM || i.Count != 3 || i.Earlier != tt.earlier || !i.Last.Equal(tt.lastEnd) {
				t.Errorf("incident = %+v, want 3 stops, %d of them before the period", i, tt.earlier)
			}
			c := Cluster{Now: now, Stops: h.stops()}
			if text := c.stopEvidence("shop/cart", pods[0].Containers[0]); !strings.HasSuffix(text, ", 3 stops of the workload") {
				t.Errorf("evidence = %q: 3 stops did not all happen in the period", text)
			}
			if text := Markdown(Report{Incidents: got}); strings.Contains(text, "before this period") != (tt.earlier > 0) {
				t.Errorf("detail does not say %d stops came before the period:\n%s", tt.earlier, text)
			}
		})
	}
}

// A container that failed and is not started again shows its end in its state,
// not in its last state.
func TestAContainerThatStaysDownIsAnIncident(t *testing.T) {
	for state, want := range map[string]int{
		`{"terminated":{"reason":"Error","finishedAt":"2026-12-16T11:59:00Z"}}`:     1,
		`{"terminated":{"reason":"Completed","finishedAt":"2026-12-16T11:59:00Z"}}`: 0,
	} {
		pods := podsOf(t, cart(now.Add(-3*time.Minute), state))
		h, _ := new(incidentLog).read(context.Background(), nil, false, Cluster{Now: now, Pods: pods})
		crashes := 0
		for _, i := range newIncidents(h, nil).Items {
			if i.Type == IncidentCrash {
				crashes++
			}
		}
		if crashes != want {
			t.Errorf("%s: %d crashes, want %d", state, crashes, want)
		}
	}
}

func TestAStopOlderThanTheLongestPeriodIsLeftOut(t *testing.T) {
	pod := ownedPod("web-1", "web")
	pod.Created = now.Add(-60 * 24 * time.Hour)
	pod.Containers = []Container{{Name: "app", Restarts: 5, LastReason: "Error", LastEndedAt: now.Add(-40 * 24 * time.Hour)}}
	h, _ := new(incidentLog).read(context.Background(), restartsProm(6*24*time.Hour), true, Cluster{Now: now, Pods: []Pod{pod}})
	if got := newIncidents(h, nil).Items; len(got) != 0 {
		t.Errorf("incidents = %+v, want none", got)
	}
}

func podsOf(t *testing.T, list string) []Pod {
	t.Helper()
	var raws []json.RawMessage
	if err := json.Unmarshal([]byte(list), &raws); err != nil {
		t.Fatal(err)
	}
	out := make([]Pod, 0, len(raws))
	for _, raw := range raws {
		p, err := parsePod(raw)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}
