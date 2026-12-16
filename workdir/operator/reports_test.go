package main

import (
	"context"
	"net/http"
	"testing"
)

func TestReconcile_ReportAccessAndInstanceEnv(t *testing.T) {
	c, rec := recordingClient(t, false)
	inst := makeInstance("ri", testNS)
	inst.Metadata.UID = "uid-123"

	if err := reconcile(context.Background(), c, inst, false); err != nil {
		t.Fatal(err)
	}

	role, ok := rec.get(http.MethodPatch, reportsRolePath(testNS, "ri"))
	if !ok {
		t.Fatal("reports Role was not applied")
	}
	rule := role["rules"].([]interface{})[0].(map[string]interface{})
	resources := rule["resources"].([]interface{})
	if len(resources) != 2 || resources[0] != "rupturareports" || resources[1] != "rupturareports/status" {
		t.Fatalf("resources = %v", resources)
	}
	for _, verb := range rule["verbs"].([]interface{}) {
		if verb == "patch" || verb == "deletecollection" || verb == "*" {
			t.Fatalf("unexpected verb %v", verb)
		}
	}
	binding, ok := rec.get(http.MethodPatch, reportsBindingPath(testNS, "ri"))
	if !ok || binding["roleRef"].(map[string]interface{})["name"] != "ruptura-ri-reports" {
		t.Fatalf("binding = %v", binding)
	}
	env := envOf(t, rec)
	if env["RUPTURA_INSTANCE_NAME"]["value"] != "ri" || env["RUPTURA_INSTANCE_UID"]["value"] != "uid-123" {
		t.Fatalf("instance env = %v %v", env["RUPTURA_INSTANCE_NAME"], env["RUPTURA_INSTANCE_UID"])
	}
}

func TestCleanup_DeletesReportAccess(t *testing.T) {
	c, rec := recordingClient(t, false)
	inst := makeInstance("ri", testNS)

	if err := cleanup(c, inst, false); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{reportsRolePath(testNS, "ri"), reportsBindingPath(testNS, "ri")} {
		if _, ok := rec.get(http.MethodDelete, path); !ok {
			t.Fatalf("%s was not deleted", path)
		}
	}
}

func TestInstanceEnvWithoutUID(t *testing.T) {
	if env := instanceEnv("ri", ""); len(env) != 1 || env[0].Name != "RUPTURA_INSTANCE_NAME" {
		t.Fatalf("env = %v", env)
	}
}
