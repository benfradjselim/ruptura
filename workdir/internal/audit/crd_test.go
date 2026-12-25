package audit

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	repoRoot  = "../../.."
	reportCRD = "rupturareports.ruptura.io"
)

// schema is the part of an OpenAPI v3 structural schema the CRD uses.
type schema struct {
	Type                 string            `yaml:"type"`
	Format               string            `yaml:"format"`
	Enum                 []string          `yaml:"enum"`
	Required             []string          `yaml:"required"`
	Properties           map[string]schema `yaml:"properties"`
	Items                *schema           `yaml:"items"`
	AdditionalProperties *schema           `yaml:"additionalProperties"`
	Preserve             bool              `yaml:"x-kubernetes-preserve-unknown-fields"`
}

// admit checks a value as the API server does and returns every field it
// would drop or refuse.
func (s schema) admit(path string, value any) []string {
	switch v := value.(type) {
	case map[string]any:
		if s.Type != "object" {
			return []string{fmt.Sprintf("%s: object, want %s", path, s.Type)}
		}
		return s.admitObject(path, v)
	case []any:
		if s.Type != "array" || s.Items == nil {
			return []string{fmt.Sprintf("%s: array, want %s", path, s.Type)}
		}
		var out []string
		for i, item := range v {
			out = append(out, s.Items.admit(fmt.Sprintf("%s[%d]", path, i), item)...)
		}
		return out
	default:
		return s.admitScalar(path, v)
	}
}

func (s schema) admitObject(path string, object map[string]any) []string {
	var out []string
	for _, name := range s.Required {
		if _, ok := object[name]; !ok {
			out = append(out, path+"."+name+": required")
		}
	}
	for name, value := range object {
		field := path + "." + name
		sub, known := s.Properties[name]
		switch {
		case known:
			out = append(out, sub.admit(field, value)...)
		case s.AdditionalProperties != nil:
			out = append(out, s.AdditionalProperties.admit(field, value)...)
		case !s.Preserve:
			out = append(out, field+": pruned")
		}
	}
	return out
}

func (s schema) admitScalar(path string, value any) []string {
	ok := false
	switch v := value.(type) {
	case string:
		ok = s.Type == "string" && (len(s.Enum) == 0 || slices.Contains(s.Enum, v))
		if s.Format == "date-time" {
			_, err := time.Parse(time.RFC3339, v)
			ok = ok && err == nil
		}
	case bool:
		ok = s.Type == "boolean"
	case float64:
		ok = s.Type == "number" || (s.Type == "integer" && v == float64(int64(v)))
	}
	if !ok {
		return []string{fmt.Sprintf("%s: %v refused by type %q, format %q, enum %v", path, value, s.Type, s.Format, s.Enum)}
	}
	return nil
}

// manifest returns the YAML documents of a file of the repository.
func manifest(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(repoRoot, path))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split("\n"+string(data), "\n---")
}

// reportSchema reads the RupturaReport schema of a manifest.
func reportSchema(t *testing.T, path string) schema {
	t.Helper()
	for _, doc := range manifest(t, path) {
		if !strings.Contains(doc, reportCRD) || !strings.Contains(doc, "kind: CustomResourceDefinition") {
			continue
		}
		var crd struct {
			Metadata struct{ Name string }
			Spec     struct {
				Versions []struct {
					Schema struct {
						OpenAPI schema `yaml:"openAPIV3Schema"`
					}
				}
			}
		}
		if err := yaml.Unmarshal([]byte(doc), &crd); err != nil {
			t.Fatal(err)
		}
		if crd.Metadata.Name == reportCRD && len(crd.Spec.Versions) == 1 {
			return crd.Spec.Versions[0].Schema.OpenAPI
		}
	}
	t.Fatalf("%s: no %s", path, reportCRD)
	return schema{}
}

// fill sets every field reachable from v, so that a field added to the report
// later is checked too.
func fill(v reflect.Value) {
	if v.Type() == reflect.TypeFor[time.Time]() {
		v.Set(reflect.ValueOf(now))
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			fill(v.Field(i))
		}
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0))
	case reflect.Map:
		value := reflect.New(v.Type().Elem()).Elem()
		fill(value)
		v.Set(reflect.MakeMap(v.Type()))
		v.SetMapIndex(reflect.ValueOf("W1").Convert(v.Type().Key()), value)
	case reflect.String:
		v.SetString("x")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(time.Hour))
	case reflect.Float64:
		v.SetFloat(1.5)
	}
}

func completeReport() Report {
	var r Report
	fill(reflect.ValueOf(&r).Elem())
	r.Type = TypeDaily
	r.Risks[0].Calibration = Ready
	return r
}

func TestRupturaReport_PassesTheCRDWhole(t *testing.T) {
	empty, _ := Build(Input{Now: now, Type: TypeInitial}, NewLedger())
	reports := map[string]Report{"complete": completeReport(), "empty cluster": empty}
	for _, path := range []string{"bundle/manifests/ruptura.io_rupturareports.yaml", "install/operator.yaml"} {
		for name, report := range reports {
			t.Run(path+"/"+name, func(t *testing.T) {
				status, err := CRStatus(report)
				if err != nil {
					t.Fatal(err)
				}
				data, err := json.Marshal(map[string]any{
					"apiVersion": "ruptura.io/v1alpha1", "kind": "RupturaReport", "metadata": map[string]any{},
					"spec": map[string]any{"instanceRef": "ruptura", "type": report.Type}, "status": status,
				})
				if err != nil {
					t.Fatal(err)
				}
				var object map[string]any
				if err := json.Unmarshal(data, &object); err != nil {
					t.Fatal(err)
				}
				lost := reportSchema(t, path).admit("", object)
				slices.Sort(lost)
				if len(lost) > 0 {
					t.Fatalf("the CRD loses or refuses:\n%s", strings.Join(lost, "\n"))
				}
			})
		}
	}
}

func TestReportCRD_CopiesAreTheSame(t *testing.T) {
	bundle, install := reportSchema(t, "bundle/manifests/ruptura.io_rupturareports.yaml"), reportSchema(t, "install/operator.yaml")
	if !reflect.DeepEqual(bundle, install) {
		t.Fatal("the CRD of install/operator.yaml differs from the bundle one")
	}
}

func TestEngineRoles_ReadDisruptionBudgets(t *testing.T) {
	paths := []string{
		"bundle/manifests/ruptura-instance-reader.clusterrole.yaml", "install/operator.yaml",
		"install/ruptura.yaml", "helm/templates/rbac.yaml",
	}
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			for _, doc := range manifest(t, path) {
				if strings.Contains(doc, "kind: ClusterRole\n") && grantsRead(doc, "poddisruptionbudgets") {
					return
				}
			}
			t.Fatal("no ClusterRole gives get and list on poddisruptionbudgets")
		})
	}
}

// install/ruptura.yaml is for plain Kubernetes, which has no such resource.
func TestEngineRoles_ReadTheClusterName(t *testing.T) {
	for _, path := range []string{"bundle/manifests/ruptura-instance-reader.clusterrole.yaml", "install/operator.yaml", "helm/templates/rbac.yaml"} {
		t.Run(path, func(t *testing.T) {
			for _, doc := range manifest(t, path) {
				if strings.Contains(doc, "kind: ClusterRole\n") && grantsRead(doc, "infrastructures") {
					return
				}
			}
			t.Fatal("no ClusterRole gives get and list on infrastructures")
		})
	}
}

// grantsRead looks at the verbs that follow a resource, as Helm templates are
// not plain YAML.
func grantsRead(role, resource string) bool {
	_, after, found := strings.Cut(role, resource)
	if !found {
		return false
	}
	verbs, _, _ := strings.Cut(after, "apiGroups")
	return strings.Contains(verbs, "get") && strings.Contains(verbs, "list")
}
