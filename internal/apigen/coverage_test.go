package main

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/provider"
)

func TestEveryProviderTypeIsMapped(t *testing.T) {
	ctx := t.Context()
	p := provider.New("test")()
	resources, sources := map[string]bool{}, map[string]bool{}
	for _, makeResource := range p.Resources(ctx) {
		var meta resource.MetadataResponse
		makeResource().Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		name := strings.TrimPrefix(meta.TypeName, "laravelforge_")
		if resources[name] {
			t.Fatalf("duplicate resource %s", name)
		}
		resources[name] = true
	}
	for _, makeSource := range p.DataSources(ctx) {
		d := makeSource()
		var meta datasource.MetadataResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		name := strings.TrimPrefix(meta.TypeName, "laravelforge_")
		if sources[name] {
			t.Fatalf("duplicate data source %s", name)
		}
		sources[name] = true
		var response datasource.SchemaResponse
		d.Schema(ctx, datasource.SchemaRequest{}, &response)
		if response.Diagnostics.HasError() || strings.Count(response.Schema.MarkdownDescription, "[Forge OpenAPI]") != 1 {
			t.Errorf("expected a single permission note on %s", name)
		}
	}
	mappedResources, mappedSources := map[string]bool{}, map[string]bool{}
	doc, err := os.ReadFile("../../API-COVERAGE.md")
	if err != nil {
		t.Fatal(err)
	}
	for operation, entry := range bindings() {
		if len(entry.sources) == 0 && len(entry.resources) == 0 && entry.note == "" {
			t.Errorf("%s has no provider mapping or explanation", operation)
		}
		for _, name := range entry.resources {
			mappedResources[name] = true
			if !bytes.Contains(doc, []byte("](docs/resources/"+name+".md)")) {
				t.Errorf("missing resource link for %s", name)
			}
		}
		for _, name := range entry.sources {
			mappedSources[name] = true
			if !bytes.Contains(doc, []byte("](docs/data-sources/"+name+".md)")) {
				t.Errorf("missing data source link for %s", name)
			}
		}
	}
	if !maps.Equal(resources, mappedResources) || !maps.Equal(sources, mappedSources) {
		for _, pair := range [][2]map[string]bool{{resources, mappedResources}, {sources, mappedSources}} {
			for name := range pair[0] {
				if !pair[1][name] {
					t.Errorf("unmapped provider type %s", name)
				}
			}
			for name := range pair[1] {
				if !pair[0][name] {
					t.Errorf("unknown provider type %s in operation catalog", name)
				}
			}
		}
	}
}

func TestRequestOverlaysAndPermissions(t *testing.T) {
	var doc document
	if err := json.Unmarshal([]byte(`{"components":{"schemas":{"Base":{"type":"object","properties":{"name":{"type":"string"},"cloud":{"type":"object","properties":{"region":{"type":"integer"}}}},"required":["name"]}}}}`), &doc); err != nil {
		t.Fatal(err)
	}
	var op operation
	if err := json.Unmarshal([]byte(`{
 "security":[{"oauth2":["site:manage-nginx"]}],"x-permissions":["server:view"],
 "requestBody":{"content":{"application/json":{"schema":{"allOf":[
   {"$ref":"#/components/schemas/Base"},
   {"properties":{"cloud":{"type":"object","properties":{"vpc":{"type":"string"}}},"nodes":{"type":"array","items":{"type":"object","properties":{"port":{"type":["integer","null"]}}}}}}
 ]}}}}
 }`), &op); err != nil {
		t.Fatal(err)
	}
	row := doc.requestInventory(op)
	for _, want := range []string{"name*", "cloud.region", "cloud.vpc", "nodes[].port", "integer?"} {
		if !strings.Contains(row, want) {
			t.Errorf("missing %s in %s", want, row)
		}
	}
	if notes, conflict := op.scopeNotes(); !conflict || !strings.Contains(notes, "site:manage-nginx") || !strings.Contains(notes, "server:view") {
		t.Fatalf("scope disagreement was hidden: %s", notes)
	}
	if !sameScopes([]string{"a", "b"}, []string{"b", "a"}) || sameScopes([]string{"a"}, nil) {
		t.Fatal("scope order changed the comparison or a missing scope was ignored")
	}
}

func TestInventoryRejectsUndocumentedChanges(t *testing.T) {
	var doc document
	doc.Paths = map[string]map[string]operation{"/new": {"get": {ID: "new.show"}}}
	if _, err := doc.coverage(nil); err == nil || !strings.Contains(err.Error(), "unmapped") {
		t.Fatal("unreviewed route accepted")
	}
	doc.Paths = nil
	if _, err := doc.coverage(nil); err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatal("missing routes accepted")
	}
}

// Optional, entirely offline reproduction with the caller's public schema.
// The ordinary tests above do not download Forge documentation.
func TestForgeOpenAPISnapshot(t *testing.T) {
	spec := os.Getenv("FORGE_OPENAPI")
	if spec == "" {
		t.Skip("set FORGE_OPENAPI to a local Forge OpenAPI JSON file")
	}
	raw, err := os.ReadFile(spec)
	if err != nil {
		t.Fatal(err)
	}
	var doc document
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	checkProviderFields(t, &doc)
	contents, err := doc.generate()
	if err != nil {
		t.Fatal(err)
	}
	inventory, err := doc.coverage(raw)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][]byte{"../provider/collections_gen.go": contents, "../../API-COVERAGE.md": inventory} {
		actual, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(actual, want) {
			t.Errorf("regenerate %s after reviewing the API changes", name)
		}
	}
}
