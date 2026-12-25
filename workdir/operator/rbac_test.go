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

// A new instance without a scope gets the audit of the cluster, whichever way
// the resource definition was installed.
func TestManifests_DefaultScopeIsCluster(t *testing.T) {
	scope := regexp.MustCompile(`scope:\n\s+type: string\n\s+enum: \[([^\]]*)\]\n\s+default: (\w+)`)
	for _, path := range []string{"../../install/operator.yaml", "../../bundle/manifests/ruptura.io_rupturainstances.yaml"} {
		t.Run(path, func(t *testing.T) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read manifest: %v", err)
			}
			field := scope.FindStringSubmatch(string(data))
			if field == nil {
				t.Fatal("no scope field in the resource definition")
			}
			if field[2] != "cluster" {
				t.Errorf("default scope = %s, want cluster", field[2])
			}
			for _, value := range []string{"pod", "workload", "namespace", "node", "cluster"} {
				if !strings.Contains(", "+field[1]+",", " "+value+",") {
					t.Errorf("scope %s is not accepted by the schema", value)
				}
			}
		})
	}
}
