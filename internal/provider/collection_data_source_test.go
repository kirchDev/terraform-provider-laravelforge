package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func sampleFields(fields []collectionField) map[string]any {
	values := map[string]any{}
	for _, field := range fields {
		key := field.wire
		if key == "" {
			key = field.name
		}
		switch field.kind {
		case "string":
			values[key] = "test"
		case "integer":
			values[key] = 913245678912345678
		case "boolean":
			values[key] = false
		case "number":
			values[key] = 14.5
		case "strings":
			values[key] = []string{"test"}
		case "integers":
			values[key] = []any{"123", 456}
		case "map":
			values[key] = map[string]string{"env": ".env"}
		case "object":
			values[key] = sampleFields(field.children)
		case "objects":
			values[key] = []any{sampleFields(field.children)}
		}
		if field.sensitive {
			values[key] = "example-sensitive"
		}
	}
	// Unknown fields and package secrets must never enter an inventory.
	values["personal_token"] = "example-sensitive"
	values["password"] = "example-sensitive"
	values["token"] = "example-sensitive"
	return values
}

func TestAllCollectionDataSources(t *testing.T) {
	if len(collectionQueries) != 55 || len(collectionDataSources()) != 55 {
		t.Fatal("the current Forge contract contains 55 collection operations")
	}
	registered := map[string]bool{}
	for _, factory := range New("test")().DataSources(t.Context()) {
		d := factory()
		var meta datasource.MetadataResponse
		d.Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		if registered[meta.TypeName] {
			t.Fatalf("duplicate data source %s", meta.TypeName)
		}
		registered[meta.TypeName] = true
	}
	for _, name := range slices.Sorted(maps.Keys(collectionQueries)) {
		t.Run(name, func(t *testing.T) {
			if !registered["laravelforge_"+name] {
				t.Fatal("collection not registered")
			}
			d := newCollectionDataSource(name).(*collectionDataSource)
			q := d.query
			config := map[string]any{}
			endpoint := q.route
			for i, key := range q.selectors {
				var value any = i + 1
				if key == "organization" || key == "region" {
					value = "demo"
				}
				config[key] = value
				endpoint = strings.ReplaceAll(endpoint, "{"+key+"}", fmt.Sprint(value))
			}
			if strings.Contains(endpoint, "{") || strings.Contains(endpoint, "}") {
				t.Fatalf("unresolved route: %s", endpoint)
			}
			encoded, err := json.Marshal(config)
			if err != nil {
				t.Fatal(err)
			}
			response, err := json.Marshal(map[string]any{"data": []any{map[string]any{"id": "913245678912345678", "attributes": sampleFields(d.model.fields)}}})
			if err != nil {
				t.Fatal(err)
			}
			d.client = serverMockClient(t, serverAPIStep{"GET " + endpoint, "", 200, string(response)})
			state := serverDataRead(t, d, string(encoded))
			if strings.Contains(state.Raw.String(), "example-sensitive") {
				t.Fatal("sensitive content was retained in state by default")
			}
			var rows types.List
			checkServerDiags(t, state.GetAttribute(t.Context(), path.Root(q.result), &rows))
			if len(rows.Elements()) != 1 {
				t.Fatal("expected a single result")
			}
			got := rows.Elements()[0].(types.Object).Attributes()
			if !got["id"].Equal(types.StringValue("913245678912345678")) {
				t.Fatal("JSON:API identifier changed")
			}
			for _, f := range d.model.fields {
				if got[f.name] == nil || got[f.name].IsNull() != f.sensitive {
					t.Errorf("field %s is missing or unexpectedly redacted", f.name)
				}
				if f.kind == "integer" && !got[f.name].Equal(types.Int64Value(913245678912345678)) {
					t.Errorf("integer precision lost in %s", f.name)
				}
			}
		})
	}
}

func TestCollectionRejectsUnsupportedQueries(t *testing.T) {
	protocol, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, config := range []string{
		`{"organization":"demo","filters":{"not_supported":"true"}}`,
		`{"organization":"demo","filters":{"name":null}}`,
		`{"organization":"demo","page_size":0}`,
		`{"organization":"demo","sort":["-missing"]}`,
		`{"organization":"demo","include":["tags,other"]}`,
		`{"organization":"../outside"}`,
	} {
		resp, err := protocol.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{TypeName: "laravelforge_servers", Config: &tfprotov6.DynamicValue{JSON: []byte(config)}})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Diagnostics) == 0 || resp.Diagnostics[0].Severity != tfprotov6.DiagnosticSeverityError {
			t.Errorf("accepted invalid collection request %s", config)
		}
	}
}

func TestCollectionRelationships(t *testing.T) {
	d := newCollectionDataSource("servers").(*collectionDataSource)
	const first = `{"data":[{"type":"servers","id":"7","attributes":{"id":7,"name":"app","provider":"aws","revoked":false},"relationships":{"tags":{"data":[{"id":"8","type":"tags"}]}}}],"included":[{"type":"tags","id":"7","attributes":{"name":"other"}},{"type":"tags","id":"8","attributes":{"name":"prod"}}],"meta":{"next_cursor":"opaque+/="}}`
	const second = `{"data":[{"type":"servers","id":"9","attributes":{"name":"web"},"relationships":{"tags":{"data":[]}}}]}`
	d.client = serverMockClient(t,
		serverAPIStep{"GET /api/orgs/demo/servers?filter%5Bname%5D=a%2Bb%26c&include=tags&page%5Bsize%5D=1&sort=-created_at%2Cname", "", 200, first},
		serverAPIStep{"GET /api/orgs/demo/servers?filter%5Bname%5D=a%2Bb%26c&include=tags&page%5Bcursor%5D=opaque%2B%2F%3D&page%5Bsize%5D=1&sort=-created_at%2Cname", "", 200, second},
	)
	state := serverDataRead(t, d, `{"organization":"demo","filters":{"name":"a+b&c"},"include":["tags"],"page_size":1,"sort":["-created_at","name"]}`)
	stateString(t, state, path.Root("servers").AtListIndex(0).AtName("tags").AtListIndex(0).AtName("name"), "prod")
	stateString(t, state, path.Root("servers").AtListIndex(0).AtName("tag_ids").AtListIndex(0), "8")
	stateString(t, state, path.Root("servers").AtListIndex(0).AtName("cloud_provider"), "aws")
	stateString(t, state, path.Root("servers").AtListIndex(1).AtName("name"), "web")
	var tags types.List
	checkServerDiags(t, state.GetAttribute(t.Context(), path.Root("servers").AtListIndex(1).AtName("tags"), &tags))
	if tags.IsNull() || len(tags.Elements()) != 0 {
		t.Fatal("expected an explicit empty tag collection")
	}
}

func stateString(t *testing.T, state tfsdk.State, key path.Path, want string) {
	t.Helper()
	var value types.String
	checkServerDiags(t, state.GetAttribute(t.Context(), key, &value))
	if !value.Equal(types.StringValue(want)) {
		t.Errorf("incorrect value at %s", key)
	}
}

func TestCollectionMalformedResponse(t *testing.T) {
	m := collectionModels["ServerResource"]
	for _, item := range []client.RawResource{
		{ID: "", Attributes: json.RawMessage(`{}`)},
		{ID: "7", Attributes: json.RawMessage(`{"ssh_port":"example-secret"}`)},
		{ID: "7", Attributes: json.RawMessage(`{"revoked":{"key":"example-secret"}}`)},
		{ID: "7", Relationships: map[string]client.Relationship{"tags": {Data: json.RawMessage(`[{"type":"tags","id":"3"}]`)}}},
		{ID: "7", Relationships: map[string]client.Relationship{"tags": {Data: json.RawMessage(`{}`)}}},
	} {
		_, err := m.result(t.Context(), []string{"tags"}, collectionRequest{include: []string{"tags"}}, []client.RawResource{item})
		if err == nil || strings.Contains(err.Error(), "example-secret") {
			t.Errorf("expected a safe error, got %v", err)
		}
	}
}

func TestAccForgeInventory(t *testing.T) {
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Errorf("unexpected mutation %s", r.Method)
		}
		switch r.URL.Path {
		case "/api/orgs/demo/events":
			if r.URL.Query().Get("include") != "initiator,site" || r.URL.Query().Get("filter[ran_as]") != "forge" {
				t.Error("event query mismatch")
			}
			_, _ = io.WriteString(w, `{"data":[{"id":"1","attributes":{"description":"deployed"},"relationships":{"initiator":{"data":{"type":"users","id":"2"}},"site":{"data":{"type":"sites","id":"2"}}}}],"included":[{"type":"sites","id":"2","attributes":{"name":"example.test","repository":{"provider":"github","url":"https://name:secret@example.test/demo/app.git"},"deployment_url":"private"}},{"type":"users","id":"2","attributes":{"name":"Ada"}}]}`)
		case "/api/orgs/demo/servers/3/sites/4/certificates":
			_, _ = io.WriteString(w, `{"data":[{"id":"7","attributes":{"active":true,"type":"letsencrypt","key_type":"ecdsa"}}]}`)
		case "/api/orgs/demo/server-credentials/3/regions/eu/vpcs":
			_, _ = io.WriteString(w, `{"data":[{"id":"vpc-2","attributes":{"name":"prod","cidrBlock":"10.0.0.0/16","subnets":[{"id":"sub-2","name":"private","cidrBlock":"10.0.0.0/24"}]}}]}`)
		case "/api/orgs/demo/servers/3/sites/4/npm/credentials":
			_, _ = io.WriteString(w, `{"data":[{"id":"npm","attributes":{"registry":"npm.example.test","scopes":["@demo"],"token":"hidden"}}]}`)
		case "/api/orgs/demo/servers/3/sites/4/commands":
			_, _ = io.WriteString(w, `{"data":[{"id":"7","attributes":{"command":"example","error_output":"internal","exit_code":2}}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(404)
		}
	}))
	const config = `
data "laravelforge_org_events" "test" {
  organization = "demo"
  include = ["site", "initiator"]
  filters = { ran_as = "forge" }
}
data "laravelforge_site_certificates" "test" {
  organization = "demo"
  server_id = 3
  site_id = 4
}
data "laravelforge_org_server_credential_vpcs" "test" {
  organization = "demo"
  credential_id = 3
  region = "eu"
}
data "laravelforge_site_npm_credentials" "test" {
  organization = "demo"
  server_id = 3
  site_id = 4
}
data "laravelforge_site_commands" "test" {
  organization = "demo"
  server_id = 3
  site_id = 4
  include_sensitive = true
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr("data.laravelforge_org_events.test", "events.0.initiator.name", "Ada"),
			resource.TestCheckResourceAttr("data.laravelforge_org_events.test", "events.0.site.name", "example.test"),
			resource.TestCheckResourceAttr("data.laravelforge_org_events.test", "events.0.site.repository.url", "https://example.test/demo/app.git"),
			resource.TestCheckNoResourceAttr("data.laravelforge_org_events.test", "events.0.site.deployment_url"),
			resource.TestCheckResourceAttr("data.laravelforge_site_certificates.test", "certificates.0.active", "true"),
			resource.TestCheckResourceAttr("data.laravelforge_org_server_credential_vpcs.test", "vpcs.0.subnets.0.cidr_block", "10.0.0.0/24"),
			resource.TestCheckResourceAttr("data.laravelforge_site_npm_credentials.test", "credentials.0.scopes.0", "@demo"),
			resource.TestCheckNoResourceAttr("data.laravelforge_site_npm_credentials.test", "credentials.0.token"),
			resource.TestCheckResourceAttr("data.laravelforge_site_commands.test", "commands.0.error_output", "internal"),
		)}},
	})
}
