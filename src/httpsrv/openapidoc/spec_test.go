package openapidoc

import (
	"os"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"ledger-beetle/httpsrv"
)

const specName = "openapi.yaml"

func TestBuildSpec_MatchesCommittedFile(t *testing.T) {
	want, err := os.ReadFile(specName)
	if err != nil {
		t.Fatalf("failed to read %s: %v", specName, err)
	}

	got, err := BuildSpec()
	if err != nil {
		t.Fatalf("BuildSpec() error = %v", err)
	}

	if string(got) != string(want) {
		// The diff is large and unhelpful inline; the fix never varies.
		t.Fatalf("%s is out of date: regenerate it with `make openapi`", specName)
	}
}

func TestBuildSpec_IsDeterministic(t *testing.T) {
	first, err := BuildSpec()
	if err != nil {
		t.Fatalf("BuildSpec() error = %v", err)
	}

	for i := range 10 {
		got, err := BuildSpec()
		if err != nil {
			t.Fatalf("BuildSpec() error on run %d = %v", i+2, err)
		}
		if string(got) != string(first) {
			t.Fatalf("run %d differs from the first: the generator is not deterministic", i+2)
		}
	}
}

func TestBuildSpec_DescribesEveryRoute(t *testing.T) {
	raw, err := BuildSpec()
	if err != nil {
		t.Fatalf("BuildSpec() error = %v", err)
	}

	var spec struct {
		OpenAPI string `yaml:"openapi"`
		Info    struct {
			Title   string `yaml:"title"`
			Version string `yaml:"version"`
		} `yaml:"info"`
		Paths      map[string]map[string]any `yaml:"paths"`
		Components struct {
			Schemas map[string]any `yaml:"schemas"`
		} `yaml:"components"`
	}
	if err := yaml.Unmarshal(raw, &spec); err != nil {
		t.Fatalf("output is not valid YAML: %v", err)
	}

	if spec.OpenAPI != "3.1.0" {
		t.Errorf("openapi = %q, want 3.1.0", spec.OpenAPI)
	}
	if spec.Info.Title != specTitle {
		t.Errorf("info.title = %q, want %q", spec.Info.Title, specTitle)
	}
	if spec.Info.Version != SpecVersion {
		t.Errorf("info.version = %q, want %q", spec.Info.Version, SpecVersion)
	}

	routes := httpsrv.DocRoutes()
	if len(routes) == 0 {
		t.Fatal("the route table is empty")
	}
	for _, route := range routes {
		methods, ok := spec.Paths[route.Path]
		if !ok {
			t.Errorf("path %s is missing from the document", route.Path)
			continue
		}
		if _, ok := methods[strings.ToLower(route.Method)]; !ok {
			t.Errorf("%s %s is missing from the document", route.Method, route.Path)
		}
	}

	for _, name := range []string{"Account", "Transfer", "ErrorBody", "AccountListResponse"} {
		if _, ok := spec.Components.Schemas[name]; !ok {
			t.Errorf("schema %q is missing; def name interception may have broken", name)
		}
	}
}
