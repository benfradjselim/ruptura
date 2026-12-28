package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestDataVolume(t *testing.T) {
	tests := []struct {
		name     string
		spec     RupturaInstanceSpec
		wantPVC  bool
		wantSize string
	}{
		{"volume claim by default", RupturaInstanceSpec{}, true, ""},
		{"persistent named explicitly", RupturaInstanceSpec{Storage: StorageConfig{Type: StoragePersistent}}, true, ""},
		{"emptyDir with the default size", RupturaInstanceSpec{Storage: StorageConfig{Type: StorageEphemeral}}, false, defaultStorageSize},
		{"emptyDir bounded by the older storageSize", RupturaInstanceSpec{Storage: StorageConfig{Type: StorageEphemeral}, StorageSize: "2Gi"}, false, "2Gi"},
		{"storage.size wins over storageSize", RupturaInstanceSpec{Storage: StorageConfig{Type: StorageEphemeral, Size: "3Gi"}, StorageSize: "2Gi"}, false, "3Gi"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			v := dataVolume("ruptura", tt.spec)
			if v.Name != "data" {
				t.Fatalf("name = %q", v.Name)
			}
			if tt.wantPVC {
				if v.PersistentVolumeClaim == nil || v.PersistentVolumeClaim.ClaimName != "ruptura-data" || v.EmptyDir != nil {
					t.Fatalf("volume = %+v, want the ruptura-data claim only", v)
				}
				return
			}
			if v.EmptyDir == nil || v.PersistentVolumeClaim != nil || v.EmptyDir.SizeLimit != tt.wantSize {
				t.Fatalf("volume = %+v, want an emptyDir of %s only", v, tt.wantSize)
			}
		})
	}
}

func TestStatusMessage(t *testing.T) {
	tests := []struct {
		name, body, want string
	}{
		{"kubernetes status", `{"kind":"Status","message":"spec.template.spec.volumes[0]: may not specify more than 1 volume type"}`, "may not specify more than 1 volume type"},
		{"plain text", "  upstream connect error \n", "upstream connect error"},
		{"empty", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := statusMessage(strings.NewReader(tt.body)); !strings.Contains(got, tt.want) || (tt.want == "" && got != "") {
				t.Fatalf("statusMessage() = %q, want %q", got, tt.want)
			}
		})
	}
}

const testClaimPath = "/api/v1/namespaces/" + testNS + "/persistentvolumeclaims/ri-data"

// The claim holds the history of the engine: it outlives its instance unless
// the instance says otherwise.
func TestReconcile_ClaimOutlivesTheInstanceUnlessAsked(t *testing.T) {
	tests := []struct {
		name, onDelete, wantKind, wantUID string
	}{
		{"kept by default", "", "", ""},
		{"kept when named explicitly", OnDeleteRetain, "", ""},
		{"deleted with the instance", OnDeleteDelete, "RupturaInstance", "uid-ri"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, calls := apiServer(t, nil)
			inst := fullInstance()
			inst.Spec.Storage.OnDelete = tt.onDelete
			if err := reconcile(context.Background(), c, inst, false); err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			written := 0
			for _, k := range calls() {
				if k.path != testClaimPath || k.method != http.MethodPatch {
					continue
				}
				written++
				// Leaving the owner out under the same field manager also removes the
				// one an earlier operator wrote.
				if kind, uid := ownerOf(k.body); kind != tt.wantKind || uid != tt.wantUID || k.manager != fieldManager {
					t.Errorf("claim owned by %q %q under %s, want %q %q under %s", kind, uid, k.manager, tt.wantKind, tt.wantUID, fieldManager)
				}
			}
			if written != 1 {
				t.Errorf("claim written %d times, want once", written)
			}
		})
	}
}

func TestCleanup_DeletesTheClaimOnlyWhenAsked(t *testing.T) {
	for onDelete, want := range map[string]bool{"": false, OnDeleteRetain: false, OnDeleteDelete: true} {
		c, calls := apiServer(t, nil)
		inst := fullInstance()
		inst.Spec.Storage.OnDelete = onDelete
		if err := cleanup(c, inst, false); err != nil {
			t.Fatalf("cleanup: %v", err)
		}
		deleted := false
		for _, k := range calls() {
			deleted = deleted || (k.path == testClaimPath && k.method == http.MethodDelete)
		}
		if deleted != want {
			t.Errorf("onDelete %q: claim deleted %v, want %v", onDelete, deleted, want)
		}
	}
}

func TestValidateSpec_StorageOnDelete(t *testing.T) {
	for value, valid := range map[string]bool{"": true, OnDeleteRetain: true, OnDeleteDelete: true, "Recycle": false} {
		err := validateSpec(RupturaInstanceSpec{Storage: StorageConfig{OnDelete: value}})
		if (err == nil) != valid {
			t.Errorf("storage.onDelete %q: error %v, want valid %v", value, err, valid)
		}
	}
}
