package main

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/provider"
)

// Fail the local snapshot check if a published request argument ceases to
// be configurable, or a detail/collection response field is dropped. This
// checks path availability. HTTP tests verify the actual values and verbs.
func checkProviderFields(t *testing.T, d *document) {
	t.Helper()
	protocol, err := providerserver.NewProtocol6WithError(provider.New("test")())()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := protocol.GetProviderSchema(t.Context(), &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range schema.Diagnostics {
		if diagnostic.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatal(diagnostic.Summary)
		}
	}
	bindings := bindings()
	for _, methods := range d.Paths {
		for method, op := range methods {
			binding := bindings[op.ID]
			if method != "get" {
				for _, name := range binding.resources {
					attrs := schema.ResourceSchemas["laravelforge_"+name].Block.Attributes
					for _, media := range op.Body.Content {
						for key := range d.fieldIndex(media.Schema) {
							for _, mapped := range projectedFields("Input", name, "", key) {
								assertField(t, op.ID, name, attrs, mapped, true)
							}
						}
					}
					for _, q := range op.Parameters {
						if q.In == "query" {
							assertField(t, op.ID, name, attrs, q.Name, true)
						}
					}
				}
				continue
			}

			response := op.Responses["200"].Content
			if _, csv := response["text/csv"]; csv {
				continue
			}
			data := response["application/vnd.api+json"].Schema.Properties["data"]
			for _, name := range binding.sources {
				attrs := schema.DataSourceSchemas["laravelforge_"+name].Block.Attributes
				kind, owner, prefix := "Detail", name, ""
				model := data.target()
				if data.Items != nil {
					// Some item lookups use a filtered collection. The canonical
					// inventory schema covers all response fields for that endpoint.
					collection := collectionNames[op.ID]
					if name != collection[0] {
						continue
					}
					model = data.Items.target()
					kind, owner, prefix = "List", model, collection[1]+"."
				}
				if model == "" {
					t.Errorf("%s has no JSON:API model", op.ID)
					continue
				}
				fields := d.fieldIndex(d.Components.Schemas[model].Properties["attributes"])
				for key := range fields {
					mapped := projectedFields(kind, owner, model, key)
					if len(mapped) == 0 {
						if protocolField(attrs, prefix+key) != nil {
							t.Errorf("%s returned excluded field %s", name, key)
						}
					}
					for _, target := range mapped {
						assertField(t, op.ID, name, attrs, prefix+target, false)
					}
				}
				for _, q := range op.Parameters {
					if q.In != "query" {
						continue
					}
					key := q.Name
					switch {
					case key == "page[cursor]":
						continue
					case key == "page[size]":
						key = "page_size"
					case strings.HasPrefix(key, "filter["):
						key = "filters"
					}
					assertField(t, op.ID, name, attrs, key, true)
				}
			}
		}
	}
}

func protocolField(attributes []*tfprotov6.SchemaAttribute, path string) *tfprotov6.SchemaAttribute {
	name, rest, child := strings.Cut(path, ".")
	name = strings.TrimSuffix(name, "[]")
	for _, a := range attributes {
		if a.Name != name {
			continue
		}
		if !child {
			return a
		}
		if a.NestedType != nil {
			return protocolField(a.NestedType.Attributes, rest)
		}
	}
	return nil
}

func assertField(t *testing.T, operation, owner string, attrs []*tfprotov6.SchemaAttribute, path string, configurable bool) {
	t.Helper()
	attr := protocolField(attrs, path)
	if attr == nil {
		t.Errorf("%s: %s.%s is missing", operation, owner, path)
		return
	}
	if configurable && !attr.Required && !attr.Optional {
		t.Errorf("%s: %s.%s is read-only", operation, owner, path)
	}
}

func TestFieldProjections(t *testing.T) {
	for _, tc := range []struct{ kind, owner, model, key, want string }{
		{"Input", "ssl_certificate", "", "existing.key", "existing_certificate.key existing_certificate_wo.key"},
		{"Input", "team", "", "users[].role.id", "users[].role_id"},
		{"Input", "team", "", "users[].role.other", "users[].role.other"},
		{"List", "NpmCredentialResource", "NpmCredentialResource", "token", ""},
		{"Detail", "site_npm_credential", "NpmCredentialResource", "token", "token"},
		{"Detail", "site", "SiteResource", "repository.branch", "branch"},
		{"List", "SiteResource", "SiteResource", "repository.branch", "repository.branch"},
	} {
		if got := strings.Join(projectedFields(tc.kind, tc.owner, tc.model, tc.key), " "); got != tc.want {
			t.Errorf("%s.%s -> %s, expected %s", tc.owner, tc.key, got, tc.want)
		}
	}
}

func TestRecursiveFieldReferences(t *testing.T) {
	var d document
	if err := json.Unmarshal([]byte(`{"components":{"schemas":{"Node":{"properties":{"name":{"type":"string"},"children":{"type":"array","items":{"$ref":"#/components/schemas/Node"}}}}}}}`), &d); err != nil {
		t.Fatal(err)
	}
	fields := d.fieldIndex(definition{Ref: "#/components/schemas/Node"})
	if len(fields) != 2 || fields["children"].shape != "list of Node" {
		t.Fatalf("unexpected fields: %v", fields)
	}
}
