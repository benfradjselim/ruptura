package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
)

const (
	testInstancePath = "/apis/ruptura.io/v1alpha1/namespaces/ruptura-system/rupturainstances/ri"
	testReaderPath   = "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/ruptura-ruptura-system-ri-reader"
	testBindings     = "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings"
)

// call is one request a fake API server received.
type call struct {
	method, path, manager string
	body                  map[string]interface{}
}

// apiServer answers GETs from objects and 404 otherwise, and records every
// request.
func apiServer(t *testing.T, objects map[string]string) (*k8sClient, func() []call) {
	t.Helper()
	var mu sync.Mutex
	var calls []call
	c := fakeServer(t, map[string]http.HandlerFunc{"/": func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		_ = json.Unmarshal(raw, &body)
		mu.Lock()
		calls = append(calls, call{r.Method, r.URL.Path, r.URL.Query().Get("fieldManager"), body})
		mu.Unlock()
		if obj, ok := objects[r.URL.Path]; ok && r.Method == http.MethodGet {
			_, _ = w.Write([]byte(obj))
			return
		}
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
		}
		_, _ = w.Write([]byte(`{}`))
	}})
	return c, func() []call {
		mu.Lock()
		defer mu.Unlock()
		return append([]call(nil), calls...)
	}
}

func ownerOf(body map[string]interface{}) (kind, uid string) {
	meta, _ := body["metadata"].(map[string]interface{})
	refs, _ := meta["ownerReferences"].([]interface{})
	if len(refs) != 1 {
		return "", ""
	}
	ref := refs[0].(map[string]interface{})
	kind, _ = ref["kind"].(string)
	uid, _ = ref["uid"].(string)
	return kind, uid
}

func fullInstance() RupturaInstance {
	inst := makeInstance("ri", testNS)
	on := true
	inst.Metadata.UID = "uid-ri"
	inst.Spec.Input.Profile = "node"
	inst.Spec.Output.ConsolePlugin.Enabled = &on
	return inst
}

// Every object must go away with the instance or with the operator manifest,
// without the operator running: an object nobody owns is a leftover. Only the
// claim, which holds the history, is kept on purpose.
func TestReconcile_EveryObjectHasAnOwner(t *testing.T) {
	for _, isOCP := range []bool{false, true} {
		c, calls := apiServer(t, map[string]string{readerRolePath: `{"metadata":{"name":"ruptura-instance-reader","uid":"uid-role"}}`})
		if err := reconcile(context.Background(), c, fullInstance(), isOCP); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		written := 0
		for _, k := range calls() {
			if k.method == http.MethodGet || k.method == http.MethodDelete || strings.HasPrefix(k.path, testInstancePath) || k.path == testClaimPath {
				continue
			}
			written++
			kind, uid := ownerOf(k.body)
			wantKind, wantUID := "ClusterRole", "uid-role"
			if strings.Contains(k.path, "/namespaces/"+testNS+"/") {
				wantKind, wantUID = "RupturaInstance", "uid-ri"
			}
			if kind != wantKind || uid != wantUID {
				t.Errorf("OpenShift %v: %s %s is owned by %q %q, want %q %q", isOCP, k.method, k.path, kind, uid, wantKind, wantUID)
			}
		}
		if written < 12 {
			t.Errorf("OpenShift %v: only %d objects written", isOCP, written)
		}
	}
}

// A finalizer blocks the deletion of the instance, its CRD and its namespace
// for ever once the operator is gone.
func TestReconcile_SetsNoFinalizerAndRemovesTheFormerOne(t *testing.T) {
	tests := []struct {
		name       string
		finalizers []string
		want       []interface{}
	}{
		{"new instance", nil, nil},
		{"instance of a former operator", []string{"other.io/x", finalizer}, []interface{}{"other.io/x"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := apiServer(t, nil)
			inst := fullInstance()
			inst.Metadata.Finalizers = tc.finalizers
			if err := reconcile(context.Background(), c, inst, false); err != nil {
				t.Fatalf("reconcile: %v", err)
			}
			var got []interface{}
			patched := false
			for _, k := range calls() {
				if k.path == testInstancePath && k.method == http.MethodPatch {
					patched = true
					got, _ = k.body["metadata"].(map[string]interface{})["finalizers"].([]interface{})
				}
			}
			if patched != (tc.want != nil) || len(got) != len(tc.want) || (len(got) > 0 && got[0] != tc.want[0]) {
				t.Errorf("finalizers patched %v to %v, want %v", patched, got, tc.want)
			}
		})
	}
}

// The ServiceAccount serves every instance of the namespace: each instance adds
// its own owner reference, so it goes away with the last one only.
func TestReconcile_SharedServiceAccountKeepsOneOwnerPerInstance(t *testing.T) {
	managers := map[string]bool{}
	for _, uid := range []string{"uid-a", "uid-b"} {
		c, calls := apiServer(t, nil)
		inst := fullInstance()
		inst.Metadata.UID = uid
		if err := reconcile(context.Background(), c, inst, false); err != nil {
			t.Fatalf("reconcile: %v", err)
		}
		for _, k := range calls() {
			if strings.HasSuffix(k.path, "/serviceaccounts/"+instanceServiceAccount) || strings.HasSuffix(k.path, "/serviceaccounts/"+agentServiceAccount) {
				managers[k.path+" "+k.manager] = true
				if labels := k.body["metadata"].(map[string]interface{})["labels"].(map[string]interface{}); labels[instanceLabel] != nil {
					t.Errorf("%s carries the label of one instance", k.path)
				}
			}
		}
	}
	if len(managers) != 4 {
		t.Errorf("field managers %v, want one per ServiceAccount and instance", managers)
	}
}

func TestEnsureGeneratedSecret_OwnsOnlyItsOwnSecret(t *testing.T) {
	tests := []struct {
		name, existing string
		wantPatch      bool
	}{
		{"made by the operator", `{"metadata":{"labels":{"app.kubernetes.io/managed-by":"ruptura-operator"}}}`, true},
		{"made by the user", `{"metadata":{}}`, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := apiServer(t, map[string]string{testSecPath: tc.existing})
			if err := ensureAPIKeySecret(c.ownedBy(fullInstance(), nil), testNS, "ri-api-key", nil); err != nil {
				t.Fatal(err)
			}
			patched := false
			for _, k := range calls() {
				if k.method != http.MethodPatch {
					continue
				}
				patched = true
				if k.manager == fieldManager {
					t.Error("the default field manager would drop the key from the Secret")
				}
				if k.body["stringData"] != nil || k.body["data"] != nil {
					t.Error("the key was rewritten")
				}
			}
			if patched != tc.wantPatch {
				t.Errorf("patched %v, want %v", patched, tc.wantPatch)
			}
		})
	}
}

func readerBinding(name, role, ns, instance string) string {
	return `{"metadata":{"name":"` + name + `","labels":{"app.kubernetes.io/instance":"` + instance + `"}},"roleRef":{"name":"` + role + `"},"subjects":[{"name":"ruptura-instance","namespace":"` + ns + `"}]}`
}

func TestSweep(t *testing.T) {
	mine := readerBinding("ruptura-ruptura-system-ri-reader", readerRole, testNS, "ri")
	tests := []struct {
		name    string
		objects map[string]string
		want    []string
	}{
		{"instance gone", map[string]string{testBindings: `{"items":[` + mine + `]}`},
			[]string{testCRBPath, testBindings + "/ruptura-ruptura-system-ri-agent-reader", alertmanagerBindingPath(testNS, "ri"), testReaderPath}},
		{"instance present", map[string]string{testBindings: `{"items":[` + mine + `]}`, testInstancePath: `{}`}, nil},
		{"binding of someone else", map[string]string{testBindings: `{"items":[` + readerBinding("team-reader", readerRole, testNS, "ri") + `]}`}, nil},
		{"other role", map[string]string{testBindings: `{"items":[` + readerBinding("ruptura-ruptura-system-ri-reader", "view", testNS, "ri") + `]}`}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			c, calls := apiServer(t, tc.objects)
			if err := sweep(c, true); err != nil {
				t.Fatalf("sweep: %v", err)
			}
			var got []string
			for _, k := range calls() {
				if k.method == http.MethodDelete {
					got = append(got, k.path)
				}
			}
			for _, path := range tc.want {
				if !strings.Contains(strings.Join(got, "\n")+"\n", path+"\n") {
					t.Errorf("%s was not deleted", path)
				}
			}
			if len(tc.want) == 0 && len(got) > 0 {
				t.Errorf("deleted %v, want nothing", got)
			}
			// The reader binding is how a gone instance is found again after a failure.
			if len(tc.want) > 0 && got[len(got)-1] != testReaderPath {
				t.Errorf("last deleted %s, want the reader binding", got[len(got)-1])
			}
		})
	}
}

func TestSweep_KeepsBindingsWhenTheInstanceCannotBeRead(t *testing.T) {
	c := fakeServer(t, map[string]http.HandlerFunc{
		testBindings: func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"items":[` + readerBinding("ruptura-ruptura-system-ri-reader", readerRole, testNS, "ri") + `]}`))
		},
		testInstancePath: func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusInternalServerError) },
		"/": func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodDelete {
				t.Errorf("deleted %s", r.URL.Path)
			}
		},
	})
	if err := sweep(c, true); err == nil {
		t.Error("the read error was swallowed")
	}
}
