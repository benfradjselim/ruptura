package main

import (
	"context"
	"net/http"
	"time"
)

const (
	// platformProbeFirstWait and platformProbeMaxWait bound the back-off
	// between probes of the Route API while it gives no definite answer.
	platformProbeFirstWait = 2 * time.Second
	platformProbeMaxWait   = 30 * time.Second
)

// routeAPIState probes the OpenShift Route API group. known is false when the
// answer is neither 200 nor 404, such as a 503 while openshift-apiserver is
// still starting after a node reboot, or a network error.
func (c *k8sClient) routeAPIState() (openShift, known bool) {
	req, _ := http.NewRequest(http.MethodGet, c.host+"/apis/route.openshift.io/v1", nil)
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return false, false
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		return true, true
	case http.StatusNotFound:
		return false, true
	}
	return false, false
}

// detectOpenShift reports whether the cluster serves the Route API. It probes
// until it gets a definite answer, waiting with back-off between probes, and
// returns false if ctx ends first. The answer holds for the life of the
// process, so a transient error must not decide it.
func detectOpenShift(ctx context.Context, c *k8sClient, wait func(time.Duration)) bool {
	delay := platformProbeFirstWait
	for {
		if openShift, known := c.routeAPIState(); known {
			return openShift
		}
		logError("platform unknown: the Route API gave no definite answer, retrying", "in", delay)
		wait(delay)
		if ctx.Err() != nil {
			return false
		}
		delay *= 2
		if delay > platformProbeMaxWait {
			delay = platformProbeMaxWait
		}
	}
}

// sleepCtx waits d or until ctx ends.
func sleepCtx(ctx context.Context) func(time.Duration) {
	return func(d time.Duration) {
		select {
		case <-ctx.Done():
		case <-time.After(d):
		}
	}
}
