package cmd

import "testing"

func TestIsNamed(t *testing.T) {
	const host = "shop/Deployment/api"
	for name, want := range map[string]bool{
		"api": true, "API": true, "shop/Deployment/api": true, "shop/api": true, "Deployment/api": true,
		"ap": false, "api-gateway": false, "p/Deployment/api": false, "": false,
	} {
		if got := isNamed(host, name); got != want {
			t.Errorf("isNamed(%q, %q) = %v, want %v", host, name, got, want)
		}
	}
}
