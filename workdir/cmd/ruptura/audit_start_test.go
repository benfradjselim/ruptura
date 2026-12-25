package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/storage"
)

// The engine opens its port after startAudit returns, and the startup probe
// waits about a minute: a slow Kubernetes API must not hold the start.
func TestStartAuditDoesNotWaitForPrometheusDiscovery(t *testing.T) {
	// Arrange
	asked := make(chan struct{}, 10)
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-r.Context().Done()
	}))
	defer server.Close()
	previous := inClusterCreds
	defer func() { inClusterCreds = previous }()
	inClusterCreds = func() (string, string, *http.Client, error) { return server.URL, "token", server.Client(), nil }
	t.Setenv("RUPTURA_THANOS_URL", "")
	store, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Act
	started := make(chan *auditAPI, 1)
	go func() { started <- startAudit(ctx, store, nil, nil, nil) }()

	// Assert
	select {
	case auditor := <-started:
		if auditor == nil {
			t.Fatal("the audit did not start")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("startAudit waits for the Prometheus discovery")
	}
	select {
	case <-asked:
	case <-time.After(3 * time.Second):
		t.Fatal("Prometheus is never looked for")
	}
}
