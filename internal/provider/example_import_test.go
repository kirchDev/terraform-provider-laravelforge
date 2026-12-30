package provider

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The examples are published verbatim by tfplugindocs. Exercise their IDs over
// protocol 6 without running a shell, configuring credentials, or reading Forge.
func TestExampleImports(t *testing.T) {
	ctx := t.Context()
	protocol, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := protocol.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, schema.Diagnostics)
	for name, spec := range schema.ResourceSchemas {
		t.Run(name, func(t *testing.T) {
			script, err := os.ReadFile(filepath.Join("..", "..", "examples", "resources", name, "import.sh"))
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Fields(string(script))
			if len(args) != 4 || args[0] != "terraform" || args[1] != "import" || args[2] != name+".example" || !strings.HasPrefix(args[3], "'") || !strings.HasSuffix(args[3], "'") {
				t.Fatalf("unexpected import command %q", script)
			}
			id := strings.Trim(args[3], "'")
			request := func(input string) *tfprotov6.ImportResourceStateResponse {
				t.Helper()
				response, err := protocol.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{TypeName: name, ID: input})
				if err != nil {
					t.Fatal(err)
				}
				return response
			}
			imported := request(id)
			checkProtocolDiagnostics(t, imported.Diagnostics)
			if len(imported.ImportedResources) != 1 || imported.ImportedResources[0].TypeName != name {
				t.Fatal("expected exactly one resource with the documented type")
			}
			state, err := imported.ImportedResources[0].State.Unmarshal(spec.ValueType())
			if err != nil {
				t.Fatal(err)
			}
			var attributes map[string]tftypes.Value
			if err := state.As(&attributes); err != nil {
				t.Fatal(err)
			}
			keys := exampleImportFields(strings.TrimPrefix(name, "laravelforge_"))
			parts := strings.Split(id, "/")
			if len(parts) != len(keys) {
				t.Fatalf("expected %v, got %q", keys, id)
			}
			for i, key := range keys {
				actual, ok := attributes[key]
				if !ok || actual.IsNull() || !actual.IsKnown() {
					t.Fatalf("missing import field %q", key)
				}
				want := tftypes.NewValue(tftypes.String, parts[i])
				if actual.Type().Is(tftypes.Number) {
					num, err := strconv.ParseInt(parts[i], 10, 64)
					if err != nil || num <= 0 {
						t.Fatalf("invalid example ID %q for %s", parts[i], key)
					}
					want = tftypes.NewValue(tftypes.Number, num)
				}
				if !actual.Equal(want) {
					t.Errorf("%s = %s, expected %s", key, actual, want)
				}
				bad := append([]string(nil), parts...)
				bad[i] = ".."
				if actual.Type().Is(tftypes.Number) {
					bad[i] = "0"
				}
				invalid := request(strings.Join(bad, "/"))
				rejected := false
				for _, diag := range invalid.Diagnostics {
					if diag.Severity == tfprotov6.DiagnosticSeverityError {
						rejected = true
					}
				}
				if !rejected {
					t.Errorf("accepted invalid %s in %q", key, bad)
				}
			}
		})
	}
}

// Keep the public import contract independent of each implementation's parser.
func exampleImportFields(name string) []string {
	var fields string
	switch name {
	case "org_role", "org_storage_provider", "recipe", "server", "team":
		fields = "id"
	case "org_server_credential", "org_team_server_credential_share":
		fields = "team_id credential_id"
	case "org_team_invite", "org_team_member":
		fields = "team_id id"
	case "org_team_recipe_share":
		fields = "team_id recipe_id"
	case "org_team_server_share":
		fields = "team_id server_id"
	case "org_server_credential_vpc":
		fields = "credential region id"
	case "database_password":
		fields = "server_id password_wo_version"
	case "server_php_cli_config", "server_php_fpm_config":
		fields = "server_id php_version"
	case "server_php_pool_config":
		fields = "server_id php_version_id"
	case "server_archive", "server_network", "server_php_cli_version", "server_php_max_execution_time", "server_php_max_upload_size", "server_php_opcache", "server_php_site_version":
		fields = "server_id"
	case "redirect_rule", "security_rule", "site_domain", "site_heartbeat", "site_scheduled_job", "webhook":
		fields = "server_id site_id id"
	case "site_domain_nginx":
		fields = "server_id site_id domain_record_id"
	case "site_composer_credential":
		fields = "server_id site_id repository"
	case "site_npm_credential":
		fields = "server_id site_id registry"
	case "site_octane":
		fields = "server_id site_id server"
	case "site_laravel_maintenance":
		fields = "server_id site_id status_code"
	case "ssl_certificate":
		fields = "server_id site_id domain_id id"
	default:
		fields = "server_id id"
		if strings.HasPrefix(name, "site_") || name == "redirect_rule_order" {
			fields = "server_id site_id"
		}
	}
	return strings.Fields("organization " + fields)
}
