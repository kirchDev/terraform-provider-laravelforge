package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestSiteWriteOnlyCapabilities(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, config string
		writeOnly    bool
	}{
		{"site_environment", `{"organization":"demo","server_id":7,"site_id":9,"environment":"EXAMPLE=true"}`, false},
		{"site_environment", `{"organization":"demo","server_id":7,"site_id":9,"environment_wo":"example-secret","environment_wo_version":1,"encryption_key_wo":"example-secret","encryption_key_wo_version":1}`, true},
		{"site", `{"organization":"demo","server_id":7,"type":"laravel","name":"example.test"}`, false},
		{"site", `{"organization":"demo","server_id":7,"type":"statamic","name":"example.test","statamic_super_user_password_wo":"example-secret","statamic_super_user_password_wo_version":1}`, true},
		{"site_git", `{"organization":"demo","server_id":7,"site_id":9,"source_control_provider":"github","repository":"org/app","branch":"main"}`, false},
		{"site_git", `{"organization":"demo","server_id":7,"site_id":9,"source_control_provider":"github","repository":"org/app","branch":"main","per_account_public_key":"example-public","per_account_private_key_wo":"example-secret","per_account_private_key_wo_version":1}`, true},
	} {
		for _, allowed := range []bool{false, true} {
			resp, err := server.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName: "laravelforge_" + tc.name, Config: &tfprotov6.DynamicValue{JSON: []byte(tc.config)}, ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: allowed},
			})
			if err != nil {
				t.Fatal(err)
			}
			invalid := false
			for _, d := range resp.Diagnostics {
				if strings.Contains(d.Summary+d.Detail, "example-secret") {
					t.Fatal("secret in diagnostics")
				}
				invalid = invalid || d.Severity == tfprotov6.DiagnosticSeverityError
			}
			if invalid != (tc.writeOnly && !allowed) {
				t.Errorf("%s write_only=%t allowed=%t invalid=%t", tc.name, tc.writeOnly, allowed, invalid)
			}
		}
	}
}

func TestSiteRepositoryFormats(t *testing.T) {
	for input, want := range map[string]string{
		"https://github.com/company/app.git":                "company/app",
		"git@github.com:company/app.git":                    "company/app",
		"ssh://git@gitlab.example.test/team/nested/app.git": "team/nested/app",
		"company/app": "company/app",
	} {
		if got := repositoryName(types.StringValue("github"), safeRepositoryURL(&input)); got.ValueString() != want {
			t.Errorf("%q became %q", input, got.ValueString())
		}
	}
	const raw = "git@host.example.test:company/app.git"
	if got := repositoryName(types.StringValue("custom"), types.StringValue(raw)); got.ValueString() != raw {
		t.Error("custom SSH URL changed")
	}
	secret := "https://name:secret@host.example.test/repo?token=secret"
	if got := safeRepositoryURL(&secret); got.ValueString() != "https://host.example.test/repo" {
		t.Error("repository URL retained credentials")
	}
}

func TestAccSiteContract(t *testing.T) {
	var mu sync.Mutex
	posts, updates := 0, 0
	deleted := false
	repo := map[string]any{"provider": "github", "url": "https://github.com/org/app.git", "branch": "main", "status": "installed"}
	attrs := map[string]any{
		"name": "example.test", "type": "statamic", "status": "installed", "user": "app_user", "isolated": true,
		"url": "https://example.test", "https": true, "aliases": []any{"www.example.test"}, "web_directory": "/public", "root_directory": "/src",
		"repository": repo, "zero_downtime_deployments": true, "shared_paths": map[string]string{"storage": "storage", "env": ".env"},
		"quick_deploy": false, "deployment_retention": 4, "wildcards": false, "php_version": "php85",
		"maintenance_mode": map[string]any{"enabled": true, "status": nil}, "app_type": "Statamic", "uses_envoyer": false,
		"deployment_script": "example-script", "deployment_url": "https://example.test/private-hook", "healthcheck_url": "https://example.test/health",
	}
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/orgs/demo/servers/7/sites":
			posts++
			body := decodeBody(r)
			expect := map[string]any{
				"name": "example.test", "type": "statamic", "domain_mode": "custom", "is_isolated": true, "isolated_user": "app_user",
				"www_redirect_type": "from-www", "allow_wildcard_subdomains": false, "root_directory": "/src", "web_directory": "/public", "php_version": "php85",
				"zero_downtime_deployments": true, "shared_paths": []any{map[string]any{"from": "env", "to": ".env"}, map[string]any{"from": "storage", "to": "storage"}},
				"repository": "org/app", "source_control_provider": "github", "source_control_provider_id": float64(3), "branch": "main", "push_to_deploy": false,
				"database_id": float64(11), "database_user_id": float64(12), "nginx_template_id": float64(14), "tags": []any{"prod"}, "statamic_super_user_password": "example-secret",
				"public_deploy_key": "example-public", "private_deploy_key": "example-private", "generate_deploy_key": true, "install_composer_dependencies": true,
			}
			if !reflect.DeepEqual(body, expect) {
				t.Error("create payload did not match the Forge contract")
			}
			writeJSONAPI(w, 202, "9", "sites", map[string]any{"status": "creating"})
		case "GET /api/orgs/demo/sites/9":
			if deleted {
				w.WriteHeader(404)
				return
			}
			if r.URL.Query().Get("include") != "tags" {
				t.Error("missing tags")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"data": map[string]any{"id": "9", "type": "sites", "attributes": attrs, "relationships": map[string]any{
					"server": map[string]any{"data": map[string]any{"type": "servers", "id": "7"}},
					"tags":   map[string]any{"data": []any{map[string]any{"type": "tags", "id": "8"}}},
				}},
				"included": []any{map[string]any{"id": "8", "type": "tags", "attributes": map[string]string{"name": "prod"}}},
			})
		case "PUT /api/orgs/demo/servers/7/sites/9":
			updates++
			body := decodeBody(r)
			switch updates {
			case 1:
				if !reflect.DeepEqual(body, map[string]any{"deployment_retention": float64(6)}) {
					t.Errorf("unexpected follow-up field count %d", len(body))
				}
				attrs["deployment_retention"] = 6
			case 2:
				expect := map[string]any{"type": "laravel", "php_version": "php86", "root_path": "/new", "directory": "/web", "push_to_deploy": true, "repository_branch": "release", "deployment_retention": float64(9)}
				if !reflect.DeepEqual(body, expect) {
					t.Error("site PUT did not match its contract")
				}
				attrs["root_directory"] = "/new"
				attrs["web_directory"] = "/web"
				attrs["php_version"] = "php86"
				attrs["type"] = "laravel"
				attrs["quick_deploy"] = true
				attrs["deployment_retention"] = 9
				repo["branch"] = "release"
			default:
				t.Error("unexpected extra site write")
			}
			w.WriteHeader(202)
		case "DELETE /api/orgs/demo/servers/7/sites/9":
			deleted = true
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	const rn = "laravelforge_site.test"
	const cfg = `
resource "laravelforge_site" "test" {
  organization = "demo"
  server_id = 7
  name = "example.test"
  type = "statamic"
  root_directory = "/src"
  web_directory = "/public"
  php_version = "php85"
  domain_mode = "custom"
  www_redirect_type = "from-www"
  allow_wildcard_subdomains = false
  is_isolated = true
  isolated_user = "app_user"
  zero_downtime_deployments = true
  shared_paths = { storage = "storage", env = ".env" }
  repository = "org/app"
  source_control_provider = "github"
  source_control_provider_id = 3
  branch = "main"
  push_to_deploy = false
  deployment_retention = 6
  database_id = 11
  database_user_id = 12
  nginx_template_id = 14
  tags = ["prod"]
  statamic_super_user_password_wo = "example-secret"
  statamic_super_user_password_wo_version = 1
  generate_deploy_key = true
  public_deploy_key = "example-public"
  private_deploy_key_wo = "example-private"
  private_deploy_key_wo_version = 1
  install_composer_dependencies = true
}
data "laravelforge_site" "read" {
  organization = "demo"
  id = laravelforge_site.test.id
}
data "laravelforge_org_site_lookup" "explicit" {
  organization = "demo"
  id = laravelforge_site.test.id
  include_sensitive = true
}
`
	updated := strings.NewReplacer(`type = "statamic"`, `type = "laravel"`, `"/src"`, `"/new"`, `"/public"`, `"/web"`, "php85", "php86", `"main"`, `"release"`, "push_to_deploy = false", "push_to_deploy = true", "retention = 6", "retention = 9").Replace(cfg)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(rn, "statamic_super_user_password_wo"), resource.TestCheckNoResourceAttr(rn, "private_deploy_key_wo"),
				resource.TestCheckResourceAttr(rn, "aliases.0", "www.example.test"), resource.TestCheckResourceAttr(rn, "tags.0", "prod"), resource.TestCheckResourceAttr(rn, "shared_paths.env", ".env"),
				resource.TestCheckResourceAttr(rn, "deployment_retention", "6"), resource.TestCheckResourceAttr(rn, "maintenance_mode", "true"),
				resource.TestCheckResourceAttr("data.laravelforge_site.read", "server_id", "7"),
				resource.TestCheckNoResourceAttr("data.laravelforge_site.read", "deployment_url"), resource.TestCheckNoResourceAttr("data.laravelforge_site.read", "deployment_script"),
				resource.TestCheckResourceAttr("data.laravelforge_org_site_lookup.explicit", "deployment_script", "example-script"))},
			{Config: strings.Replace(cfg, "retention = 6", "retention = 101", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Invalid release retention")},
			{Config: strings.NewReplacer(`  name = "example.test"`, "", "server_id = 7", "server_id = 8").Replace(cfg), PlanOnly: true, ExpectError: regexp.MustCompile("Site name required")},
			{Config: updated, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "type", "laravel"), resource.TestCheckResourceAttr(rn, "branch", "release"), resource.TestCheckResourceAttr(rn, "push_to_deploy", "true"))},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || updates != 2 || !deleted {
		t.Errorf("posts=%d updates=%d deleted=%t", posts, updates, deleted)
	}
}

func TestAccSiteGit(t *testing.T) {
	var mu sync.Mutex
	changes := 0
	repository, branch := "org/old", "main"
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "GET /api/orgs/demo/sites/9":
			writeJSONAPI(w, 200, "9", "sites", map[string]any{"repository": map[string]any{"provider": "github", "url": "https://github.com/" + repository + ".git", "branch": branch, "status": "installed"}})
		case "GET /api/orgs/demo/servers/7/sites":
			_, _ = fmt.Fprint(w, `{"data":[{"id":"9","type":"sites"}]}`)
		case "PUT /api/orgs/demo/servers/7/sites/9/git":
			changes++
			body := decodeBody(r)
			if body["repository"] != "org/app" || body["source_control_provider"] != "github" || body["source_control_provider_id"] != float64(3) {
				t.Error("invalid Git connection")
			}
			_, sentPrivate := body["per_account_private_key"]
			_, sentPublic := body["per_account_public_key"]
			if sentPrivate != (changes != 2) || sentPublic != sentPrivate {
				t.Error("unexpected key rotation")
			}
			repository = "org/app"
			branch, _ = body["branch"].(string)
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	cfg := func(branch string, version int) string {
		return fmt.Sprintf(`
resource "laravelforge_site_git" "test" {
  organization = "demo"
  server_id = 7
  site_id = 9
  source_control_provider = "github"
  source_control_provider_id = 3
  repository = "org/app"
  branch = %q
  per_account_public_key = "example-public"
  per_account_private_key_wo = "example-private"
  per_account_private_key_wo_version = %d
}
`, branch, version)
	}
	const rn = "laravelforge_site_git.test"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), TerraformVersionChecks: []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg("main", 1), Check: resource.TestCheckNoResourceAttr(rn, "per_account_private_key_wo")},
			{Config: cfg("release", 1), Check: resource.TestCheckResourceAttr(rn, "branch", "release")},
			{Config: cfg("release", 2), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "demo/7/9", ImportStateVerifyIdentifierAttribute: "site_id", ImportStateVerifyIgnore: []string{"source_control_provider_id", "per_account_public_key", "per_account_private_key_wo_version"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if changes != 3 {
		t.Errorf("unexpected number of Git changes: %d", changes)
	}
}
