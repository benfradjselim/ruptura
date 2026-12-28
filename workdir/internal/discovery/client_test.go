package discovery

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// Kubernetes replaces the token file about every hour. A cluster that does not
// extend expired tokens refuses the one read at start.
func TestInClusterClientSendsTheRenewedToken(t *testing.T) {
	// Arrange
	var got string
	server := httptest.NewTLSServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { got = r.Header.Get("Authorization") }))
	defer server.Close()
	tokenPath := filepath.Join(t.TempDir(), "token")
	writeToken := func(value string) {
		t.Helper()
		if err := os.WriteFile(tokenPath, []byte(value+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	client := &http.Client{Transport: newClusterTransport(tokenPath, server.Client().Transport)}
	call := func() string {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer first")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if req.Header.Get("Authorization") != "Bearer first" {
			t.Error("the caller's request was changed")
		}
		return got
	}

	// Act and assert
	writeToken("first")
	if auth := call(); auth != "Bearer first" {
		t.Fatalf("Authorization = %q", auth)
	}
	writeToken("second")
	if auth := call(); auth != "Bearer second" {
		t.Fatalf("after a renewal, Authorization = %q, want the new token", auth)
	}
	if err := os.Remove(tokenPath); err != nil {
		t.Fatal(err)
	}
	if auth := call(); auth != "Bearer first" {
		t.Fatalf("with no token file, Authorization = %q, want the caller's token", auth)
	}
}
