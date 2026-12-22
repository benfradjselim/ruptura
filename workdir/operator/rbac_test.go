package main

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// The sweep and the owner references need rights that both install paths must
// grant: the plain manifest and the OLM bundle.
func TestManifests_GrantWhatCleanupNeeds(t *testing.T) {
	manifests := []string{
		"../../install/operator.yaml",
		"../../bundle/manifests/ruptura-operator.clusterserviceversion.yaml",
	}
	tests := []struct {
		name string
		rule string
		verb string
	}{
		{"list the bindings of deleted instances", `resources: \["clusterrolebindings"\]\n\s+verbs: \[([^\]]*)\]`, "list"},
		{"delete the bindings of deleted instances", `resources: \["clusterrolebindings"\]\n\s+verbs: \[([^\]]*)\]`, "delete"},
		{"read the ClusterRole that owns the bindings", `resources: \["clusterroles"\]\n\s+resourceNames: \["ruptura-instance-reader"\]\n\s+verbs: \[([^\]]*)\]`, "get"},
	}
	for _, path := range manifests {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read manifest: %v", err)
		}
		for _, tt := range tests {
			t.Run(tt.name+" in "+path, func(t *testing.T) {
				rule := regexp.MustCompile(tt.rule).FindStringSubmatch(string(data))
				if rule == nil {
					t.Fatalf("no rule matches %s", tt.rule)
				}
				if !strings.Contains(rule[1], `"`+tt.verb+`"`) {
					t.Fatalf("verbs = %s, want %s", rule[1], tt.verb)
				}
			})
		}
	}
}
