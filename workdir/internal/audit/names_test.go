package audit

import "testing"

// A name that starts with another one is another object: worker-10 is not
// worker-1, and the quota team-a is not the one of team.
func TestAnnounces_ComparesWholeNames(t *testing.T) {
	tests := []struct {
		name, family, risk, failing string
		want                        bool
	}{
		{"pressure on the same node", familyDisk, "worker-1:/var", "worker-1/DiskPressure", true},
		{"node without a filesystem", familyDisk, "worker-1:/var", "worker-1", true},
		{"same filesystem", familyDisk, "worker-1:/var", "worker-1:/var", true},
		{"node whose name starts the same", familyDisk, "worker-10:/var", "worker-1", false},
		{"node whose name ends the same", familyDisk, "infra-worker-1:/var", "worker-1", false},
		{"pressure on a node whose name starts the same", familyDisk, "worker-1:/var", "worker-10/DiskPressure", false},
		{"filesystem under another", familyDisk, "worker-1:/var", "worker-1:/", false},
		{"same quota", familyQuota, "team/compute/pods", "team/compute/pods", true},
		{"quota of a namespace whose name ends the same", familyQuota, "my-team/compute/pods", "team/compute/pods", false},
		{"resource whose name starts the same", familyQuota, "team/compute/requests.cpu", "team/compute/requests", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Prediction{Family: tt.family, Subject: tt.risk}
			if got := p.announces(failure{family: tt.family, subject: tt.failing}); got != tt.want {
				t.Fatalf("%q announces %q = %v, want %v", tt.risk, tt.failing, got, tt.want)
			}
		})
	}
}
