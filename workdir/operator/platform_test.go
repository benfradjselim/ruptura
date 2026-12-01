package main

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// The Route API answers 503 while openshift-apiserver starts after a node
// reboot: detection waits for a definite answer instead of deciding "not
// OpenShift" for the life of the process (lab, 2026-12-01).
func TestDetectOpenShift(t *testing.T) {
	for _, tc := range []struct {
		name     string
		statuses []int
		want     bool
		calls    int
	}{
		{"openshift", []int{http.StatusOK}, true, 1},
		{"kubernetes", []int{http.StatusNotFound}, false, 1},
		{"openshift after a reboot", []int{http.StatusServiceUnavailable, http.StatusServiceUnavailable, http.StatusOK}, true, 3},
		{"kubernetes after errors", []int{http.StatusInternalServerError, http.StatusNotFound}, false, 2},
	} {
		calls := 0
		c := fakeServer(t, map[string]http.HandlerFunc{
			"/apis/route.openshift.io/v1": func(w http.ResponseWriter, r *http.Request) {
				i := calls
				if i >= len(tc.statuses) {
					i = len(tc.statuses) - 1
				}
				w.WriteHeader(tc.statuses[i])
				calls++
			},
		})
		var waits []time.Duration
		got := detectOpenShift(context.Background(), c, func(d time.Duration) { waits = append(waits, d) })
		if got != tc.want || calls != tc.calls {
			t.Errorf("%s: got %v after %d calls, want %v after %d", tc.name, got, calls, tc.want, tc.calls)
		}
		for i := 1; i < len(waits); i++ {
			if waits[i] < waits[i-1] || waits[i] > platformProbeMaxWait {
				t.Errorf("%s: waits %v do not back off within %v", tc.name, waits, platformProbeMaxWait)
			}
		}
	}
}

// With no definite answer, detection stops when the operator shuts down.
func TestDetectOpenShiftStopsOnShutdown(t *testing.T) {
	c := fakeServer(t, map[string]http.HandlerFunc{
		"/apis/route.openshift.io/v1": func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) },
	})
	ctx, cancel := context.WithCancel(context.Background())
	waited := 0
	got := detectOpenShift(ctx, c, func(time.Duration) {
		waited++
		if waited == 3 {
			cancel()
		}
	})
	if got || waited != 3 {
		t.Fatalf("got %v after %d waits", got, waited)
	}
}
