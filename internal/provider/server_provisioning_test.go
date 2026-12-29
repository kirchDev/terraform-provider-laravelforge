package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func testOptions(values map[string]attr.Value) types.Object {
	kinds := make(map[string]attr.Type, len(values))
	for k, v := range values {
		switch v.(type) {
		case types.Int64:
			kinds[k] = types.Int64Type
		case types.String:
			kinds[k] = types.StringType
		case types.Bool:
			kinds[k] = types.BoolType
		}
	}
	return types.ObjectValueMust(kinds, values)
}

func TestServerProvisioning(t *testing.T) {
	for _, provider := range []string{"aws", "ocean2", "hetzner", "vultr", "akamai", "laravel", "custom"} {
		t.Run(provider, func(t *testing.T) {
			config := serverResourceModel{
				serverFields:       serverFields{Name: types.StringValue("new"), CloudProvider: types.StringValue(provider), Type: types.StringValue("openclaw"), PHPVersion: types.StringValue("php86"), DatabaseType: types.StringValue("mysql84"), UbuntuVersion: types.StringValue("26.04")},
				serverProvisioning: serverProvisioning{TeamID: types.Int64Value(4), RecipeID: types.Int64Value(8), Database: types.StringValue("app")},
			}
			targets := map[string]*types.Object{"aws": &config.AWS, "ocean2": &config.Ocean2, "hetzner": &config.Hetzner, "vultr": &config.Vultr, "akamai": &config.Akamai, "laravel": &config.Laravel, "custom": &config.Custom}
			fields := map[string]attr.Value{"region_id": types.StringValue("region"), "size_id": types.StringValue("small")}
			if provider == "custom" {
				fields = map[string]attr.Value{"ip_address": types.StringValue("192.0.2.3"), "ssh_port": types.Int64Value(2222), "behind_nat": types.BoolValue(false), "nat_ssh_port": types.Int64Null()}
			}
			if provider == "aws" {
				fields["disk_size"] = types.Int64Value(2000)
			}
			if provider == "hetzner" {
				fields["network_id"] = types.Int64Value(7)
				fields["enable_weekly_backups"] = types.BoolValue(true)
			}
			if provider == "laravel" {
				fields["vpc_uuid"] = types.StringValue("network")
			}
			*targets[provider] = testOptions(fields)
			var d diag.Diagnostics
			config.checkServer(&d, true)
			if d.HasError() {
				t.Fatal(d)
			}
			body, err := config.createBody()
			if err != nil {
				t.Fatal(err)
			}
			got, ok := body[provider].(map[string]any)
			if !ok || body["provider"] != provider || body["add_key_to_source_control"] != false || body["recipe_id"] != int64(8) || body["team_id"] != int64(4) || body["php_version"] != "php86" || body["database"] != "app" {
				t.Fatalf("unexpected provisioning body: %#v", body)
			}
			if provider == "custom" && (got["behind_nat"] != false || got["ssh_port"] != int64(2222) || len(got) != 3) {
				t.Fatalf("custom values: %v", got)
			}
			if provider == "hetzner" && (got["network_id"] != int64(7) || got["enable_weekly_backups"] != true) {
				t.Fatalf("hetzner values: %v", got)
			}
			for key := range body {
				if key == "timezone" || key == "size" || key == "region" || key == "tags" || key == "credential_id" {
					t.Errorf("unconfigured field %s", key)
				}
			}
		})
	}
}

func TestServerLegacyAndTagDrift(t *testing.T) {
	m := serverResourceModel{serverFields: serverFields{Name: types.StringValue("legacy"), Type: types.StringValue("web"), UbuntuVersion: types.StringValue("22.04"), CloudProvider: types.StringValue("hetzner"), DatabaseType: types.StringValue("mysql8")}}
	var d diag.Diagnostics
	m.checkServer(&d, false)
	if d.HasError() {
		t.Fatalf("existing server cannot refresh: %v", d)
	}
	m.checkServer(&d, true)
	if d.ErrorsCount() != 3 {
		t.Fatalf("expected Ubuntu, database type and missing provisioning diagnostics: %v", d)
	}
	var item client.RawResource
	if err := json.Unmarshal([]byte(`{"relationships":{"tags":{"data":[{"type":"tags","id":"7"}]}}}`), &item); err != nil {
		t.Fatal(err)
	}
	prior := types.SetValueMust(types.StringType, []attr.Value{types.StringValue("old")})
	if _, err := tagSet(t.Context(), item, prior); err == nil {
		t.Fatal("missing included tag silently cleared the configured set")
	}
	item.Included = []client.RawResource{
		{ID: "6", Type: "tags", Attributes: json.RawMessage(`{"name":"unrelated"}`)},
		{ID: "7", Type: "tags", Attributes: json.RawMessage(`{"name":"changed"}`)},
	}
	tags, err := tagSet(t.Context(), item, prior)
	if err != nil || len(tags.Elements()) != 1 || !tags.Elements()[0].Equal(types.StringValue("changed")) {
		t.Fatalf("tags=%v err=%v", tags, err)
	}
	item.Relationships["tags"] = client.Relationship{Data: json.RawMessage("[]")}
	tags, err = tagSet(t.Context(), item, prior)
	if err != nil || tags.IsNull() || len(tags.Elements()) != 0 {
		t.Errorf("empty tags=%v err=%v", tags, err)
	}
}

func TestAccServerProvisioning(t *testing.T) {
	var mu sync.Mutex
	created, deleted := false, false
	reads, updates := 0, 0
	name := "api"
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/orgs/test/servers":
			body := decodeBody(r)
			want := map[string]any{"name": "api", "type": "web", "provider": "aws", "ubuntu_version": "24.04", "aws": map[string]any{"region_id": "region", "size_id": "small", "disk_size": float64(20)}, "tags": []any{"prod"}, "add_key_to_source_control": false}
			if created || !reflect.DeepEqual(body, want) {
				t.Errorf("unexpected create: %#v", body)
			}
			created = true
			writeJSONAPI(w, http.StatusAccepted, "9", "servers", map[string]any{"is_ready": false})
		case "GET /api/orgs/test/servers/9":
			if deleted {
				if r.URL.RawQuery != "" {
					t.Error("delete-only preservation flag leaked into read")
				}
				w.WriteHeader(404)
				return
			}
			if r.URL.Query().Get("include") != "tags" {
				t.Error("missing tag include")
			}
			reads++
			_, _ = fmt.Fprintf(w, `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":%q,"provider":"aws","type":"web","ubuntu_version":"24.04","ip_address":"192.0.2.3","timezone":"UTC","is_ready":%t,"ssh_port":22,"php_cli_version":"8.6"},"relationships":{"tags":{"data":[{"id":"7","type":"tags"}]}}},"included":[{"id":"7","type":"tags","attributes":{"name":"prod"}}]}`, name, reads >= 2)
		case "PUT /api/orgs/test/servers/9":
			body := decodeBody(r)
			if !reflect.DeepEqual(body, map[string]any{"name": "api2"}) {
				t.Errorf("unexpected update fields: %v", body)
			}
			updates++
			name = "api2"
			w.WriteHeader(200)
		case "DELETE /api/orgs/test/servers/9":
			if r.URL.Query().Get("preserve_at_provider") != "true" {
				t.Error("server preservation missing")
			}
			deleted = true
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	const rn = "laravelforge_server.test"
	cfg := func(name, version string) string {
		return fmt.Sprintf(`
resource "laravelforge_server" "test" {
  organization = "test"
  name = %q
  type = "web"
  cloud_provider = "aws"
  ubuntu_version = %q
  aws = { region_id = "region", size_id = "small", disk_size = 20 }
  tags = ["prod"]
  preserve_at_provider = true
}
`, name, version)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("api", "24.04"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "9"), resource.TestCheckResourceAttr(rn, "is_ready", "true"),
				resource.TestCheckResourceAttr(rn, "php_cli_version", "8.6"), resource.TestCheckResourceAttr(rn, "tags.0", "prod"))},
			{Config: cfg("api", "22.04"), PlanOnly: true, ExpectError: regexp.MustCompile("Unsupported Forge value")},
			{Config: cfg("api2", "24.04"), Check: resource.TestCheckResourceAttr(rn, "name", "api2")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if !created || !deleted || updates != 1 {
		t.Errorf("created=%t deleted=%t updates=%d", created, deleted, updates)
	}
}

func TestAccServerArchive(t *testing.T) {
	var mu sync.Mutex
	archived := false
	creates, deletes := 0, 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/orgs/demo/servers/archives":
			switch {
			case r.URL.Query().Get("page[cursor]") == "":
				_, _ = io.WriteString(w, `{"data":[{"id":"3"}],"meta":{"next_cursor":"page-two"}}`)
			case archived:
				_, _ = io.WriteString(w, `{"data":[{"id":"8"}]}`)
			default:
				_, _ = io.WriteString(w, `{"data":[]}`)
			}
		case "POST /api/orgs/demo/servers/archives":
			if body := decodeBody(r); !reflect.DeepEqual(body, map[string]any{"server_id": float64(8)}) {
				t.Errorf("body=%v", body)
			}
			archived = true
			creates++
			w.WriteHeader(202)
		case "DELETE /api/orgs/demo/servers/archives/8":
			archived = false
			deletes++
			w.WriteHeader(202)
		case "GET /api/orgs/demo/servers/8/key":
			writeJSONAPI(w, 200, "8", "serverKeys", map[string]any{"public_key": "example", "fingerprint": "fingerprint"})
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	const cfg = `
data "laravelforge_server_key" "current" {
 organization = "demo"
 server_id = 8
}
resource "laravelforge_server_archive" "test" {
 organization = "demo"
 server_id = 8
}
`
	const rn = "laravelforge_server_archive.test"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "server_id", "8"), resource.TestCheckResourceAttr("data.laravelforge_server_key.current", "fingerprint", "fingerprint"))},
			{ResourceName: rn, ImportState: true, ImportStateId: "demo/8", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "server_id"},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if creates != 1 || deletes != 1 || archived {
		t.Errorf("creates=%d deletes=%d archived=%t", creates, deletes, archived)
	}
}
