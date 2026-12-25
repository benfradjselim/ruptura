package discovery

import "testing"

func TestNamedAfter(t *testing.T) {
	tests := []struct {
		kind, workload, objectKind, object string
		want                               bool
	}{
		{"Deployment", "api", "ReplicaSet", "api-7d9f", true},
		{"Deployment", "api", "Pod", "api-7d9f-x1", true},
		{"Deployment", "api", "ReplicaSet", "api-gateway-7d9f", false},
		{"Deployment", "api", "Pod", "api-gateway-7d9f-x1", false},
		{"Deployment", "api", "Pod", "apis-7d9f-x1", false},
		{"Deployment", "api", "Service", "api-7d9f", false},
		{"StatefulSet", "db", "Pod", "db-1", true},
		{"StatefulSet", "db", "Pod", "db-replica-1", false},
		{"DaemonSet", "agent", "Pod", "agent-q8w2e", true},
		{"ReplicaSet", "api-7d9f", "Pod", "api-7d9f-x1", true},
		{"Job", "import", "Pod", "import-x1k2p", true},
		{"Job", "import", "Pod", "import-3-x1k2p", true},
		{"Job", "import", "Pod", "import-old-x1k2p", false},
		{"CronJob", "backup", "Job", "backup-29381280", true},
		{"CronJob", "backup", "Pod", "backup-29381280-x1k2p", true},
		{"CronJob", "backup", "Job", "backup-weekly-29381280", false},
	}
	for _, tt := range tests {
		if got := NamedAfter(tt.kind, tt.workload, tt.objectKind, tt.object); got != tt.want {
			t.Errorf("NamedAfter(%s %s, %s %s) = %v, want %v", tt.kind, tt.workload, tt.objectKind, tt.object, got, tt.want)
		}
	}
}
