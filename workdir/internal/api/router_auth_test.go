package api

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/gorilla/mux"
)

// publicRoutes answer without a key: the probes, the metrics scrape and the
// sign-in calls. Anything else must ask for the key.
var publicRoutes = map[string]bool{
	"GET /api/v2/health":       true,
	"GET /api/v2/ready":        true,
	"GET /api/v2/version":      true,
	"GET /api/v2/metrics":      true,
	"POST /api/v2/auth/setup":  true,
	"POST /api/v2/auth/login":  true,
	"POST /api/v2/auth/logout": true,
}

func TestEveryOtherRouteAsksForTheKey(t *testing.T) {
	const key = "the-key-of-this-test"
	router := (&Handlers{apiKey: key}).NewRouter().(*mux.Router)
	variable := regexp.MustCompile(`\{[^}]*\}`)
	checked := 0
	err := router.Walk(func(route *mux.Route, _ *mux.Router, _ []*mux.Route) error {
		path, err := route.GetPathTemplate()
		methods, errMethods := route.GetMethods()
		if err != nil || errMethods != nil {
			return nil // a prefix, not an endpoint
		}
		for _, method := range methods {
			if publicRoutes[method+" "+path] {
				continue
			}
			target := variable.ReplaceAllString(strings.Replace(path, "{signal:metrics|logs|traces}", "metrics", 1), "x")
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
			if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), key) {
				t.Errorf("%s %s without a key: status %d, body %.60q", method, path, rec.Code, rec.Body.String())
			}
			checked++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if checked < 40 {
		t.Fatalf("only %d routes checked", checked)
	}
}

func TestRefreshWithTheKey(t *testing.T) {
	const key = "the-key-of-this-test"
	req := httptest.NewRequest(http.MethodPost, "/api/v2/auth/refresh", nil)
	req.Header.Set("Authorization", "Bearer "+key)
	rec := httptest.NewRecorder()
	(&Handlers{apiKey: key}).NewRouter().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d", rec.Code)
	}
}
