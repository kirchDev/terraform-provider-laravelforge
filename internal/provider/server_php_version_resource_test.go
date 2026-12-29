package provider

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

const (
	serverPHPTestRoot     = "/api/orgs/test/servers/3/php/"
	serverPHPTestItem     = `{"id":"42","attributes":{"version":"8.6","binary_name":"php8.6","patch_version":"8.6.1","package_version":"8.6.1-2","status":"installed"}}`
	serverPHPTestResponse = `{"data":` + serverPHPTestItem + `}`
)

func checkServerPHPString(t *testing.T, state tfsdk.State, name, want string) {
	t.Helper()
	var actual types.String
	checkServerDiags(t, state.GetAttribute(t.Context(), path.Root(name), &actual))
	if !actual.Equal(types.StringValue(want)) {
		t.Errorf("unexpected value for %s", name)
	}
}

func TestServerPHPVersionAsyncLifecycle(t *testing.T) {
	const endpoint = serverPHPTestRoot + "versions"
	const plan = `{"organization":"test","server_id":3,"version":"8.6","cli_default":false}`
	read := serverAPIStep{"GET " + endpoint + "/42", "", 200, serverPHPTestResponse}
	c := serverMockClient(t,
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":[{"id":"7"}]}`},
		serverAPIStep{"POST " + endpoint, `{"version":"php86","cli_default":false}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":[{"id":"7"},{"id":"9","attributes":{"version":"8.4"}},` + serverPHPTestItem + `]}`},
		serverAPIStep{"GET " + endpoint + "/42", "", 200, `{"data":{"id":"42","attributes":{"status":"installing","version":"8.6","patch_version":null}}}`},
		read,
		serverAPIStep{"PUT " + serverPHPTestRoot + "cli-version", `{"php_version":"8.6"}`, 204, ""},
		serverAPIStep{"GET " + serverPHPTestRoot + "cli-version", "", 200, `{"data":{"id":"7","attributes":{"version":"8.5"}}}`},
		serverAPIStep{"GET " + serverPHPTestRoot + "cli-version", "", 200, serverPHPTestResponse},
		serverAPIStep{"PUT " + serverPHPTestRoot + "site-version", `{"php_version":"8.6"}`, 204, ""},
		serverAPIStep{"GET " + serverPHPTestRoot + "site-version", "", 200, serverPHPTestResponse},
		read, read, read, read,
		serverAPIStep{"DELETE " + endpoint + "/42", "", 202, ""},
		serverAPIStep{"GET " + endpoint + "/42", "", 404, ""},
	)
	r := &serverPHPVersionResource{client: c}
	created := serverCreate(t, r, plan)
	checkServerDiags(t, created.Diagnostics)
	var m serverPHPVersionResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 42 || m.Version.ValueString() != "8.6" || m.PatchVersion.ValueString() != "8.6.1" || m.PackageVersion.ValueString() != "8.6.1-2" || m.Status.ValueString() != "installed" {
		t.Fatal("PHP installation was not reconciled")
	}
	update := serverUpdate(t, r, created.State, `{"organization":"test","server_id":3,"version":"php86","id":42,"cli_default":true,"site_default":true}`)
	checkServerDiags(t, update.Diagnostics)
	checkServerPHPString(t, update.State, "version", "php86")
	// Forgetting default flags must not implicitly patch the installation or choose a fallback.
	forgot := serverUpdate(t, r, update.State, `{"organization":"test","server_id":3,"version":"php86","id":42}`)
	checkServerDiags(t, forgot.Diagnostics)
	imported := serverImport(t, r, "test/3/42")
	checkServerPHPString(t, imported, "version", "php86")
	data := serverDataRead(t, &serverPHPVersionDataSource{client: c}, `{"organization":"test","server_id":3,"id":42}`)
	checkServerPHPString(t, data, "version", "8.6")
	checkServerPHPString(t, data, "package_version", "8.6.1-2")
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestServerPHPDefaults(t *testing.T) {
	const plan = `{"organization":"test","server_id":3,"php_version":"php86"}`
	const config = `{"organization":"test","server_id":3}`
	for _, kind := range []string{"cli", "site"} {
		t.Run(kind, func(t *testing.T) {
			endpoint := serverPHPTestRoot + kind + "-version"
			read := serverAPIStep{"GET " + endpoint, "", 200, serverPHPTestResponse}
			c := serverMockClient(t,
				serverAPIStep{"PUT " + endpoint, `{"php_version":"8.6"}`, 204, ""},
				read, read, read,
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"40","attributes":{"version":"8.5","patch_version":null,"package_version":null}}}`},
			)
			var r resource.ResourceWithImportState = &serverPHPCLIVersionResource{client: c}
			if kind == "site" {
				r = &serverPHPSiteVersionResource{client: c}
			}
			created := serverCreate(t, r, plan)
			checkServerDiags(t, created.Diagnostics)
			checkServerPHPString(t, created.State, "php_version", "php86")
			checkServerPHPString(t, created.State, "version", "8.6")
			imported := serverImport(t, r, "test/3")
			checkServerPHPString(t, imported, "php_version", "8.6")
			var data tfsdk.State
			if kind == "site" {
				data = serverDataRead(t, &serverPHPSiteVersionDataSource{client: c}, config)
			} else {
				data = serverDataRead(t, &serverPHPCLIVersionDataSource{client: c}, config)
			}
			for _, state := range []tfsdk.State{created.State, imported, data} {
				checkServerPHPString(t, state, "patch_version", "8.6.1")
				checkServerPHPString(t, state, "package_version", "8.6.1-2")
				var id types.Int64
				checkServerDiags(t, state.GetAttribute(t.Context(), path.Root("php_version_id"), &id))
				if id.ValueInt64() != 42 {
					t.Fatal("missing default installation ID")
				}
			}
			refresh := resource.ReadResponse{State: created.State}
			r.Read(t.Context(), resource.ReadRequest{State: created.State}, &refresh)
			checkServerDiags(t, refresh.Diagnostics)
			checkServerPHPString(t, refresh.State, "php_version", "8.5")
			var patch types.String
			checkServerDiags(t, refresh.State.GetAttribute(t.Context(), path.Root("patch_version"), &patch))
			if !patch.IsNull() {
				t.Fatal("missing patch version was not null")
			}
		})
	}
}

func TestServerPHPVersionInputs(t *testing.T) {
	for _, test := range []struct {
		in, key, display string
	}{
		{"php5", "php5", "5"}, {"php56-old", "php56-old", "5.6"}, {"5.6", "php56", "5.6"},
		{"php74", "php74", "7.4"}, {"8.6", "php86", "8.6"}, {"php8.6", "php86", "8.6"},
	} {
		if serverPHPKey(test.in) != test.key || serverPHPDisplay(test.in) != test.display || !validServerPHPKey(test.key) {
			t.Errorf("incorrect version mapping for %q", test.in)
		}
	}
	for _, r := range []resource.ResourceWithValidateConfig{&serverPHPVersionResource{}, &serverPHPCLIVersionResource{}, &serverPHPSiteVersionResource{}} {
		cfg := `{"version":"php99"}`
		if _, install := r.(*serverPHPVersionResource); !install {
			cfg = `{"php_version":"php5"}`
		}
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, cfg)}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("%T accepted an unsupported release", r)
		}
	}
}

func TestAccServerPHPVersion(t *testing.T) {
	const endpoint = serverPHPTestRoot + "versions"
	var mu sync.Mutex
	installed := false
	var installations, defaults, removals int
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.RequestURI() {
		case "GET " + endpoint:
			result := ""
			if installed {
				result = serverPHPTestItem
			}
			_, _ = io.WriteString(w, `{"data":[`+result+`]}`)
		case "POST " + endpoint:
			body := decodeBody(req)
			if body["version"] != "php86" || len(body) != 1 {
				t.Error("wrong PHP installation request")
			}
			installations++
			installed = true
			w.WriteHeader(202)
		case "GET " + endpoint + "/42":
			if !installed {
				w.WriteHeader(404)
				return
			}
			_, _ = io.WriteString(w, serverPHPTestResponse)
		case "GET " + serverPHPTestRoot + "cli-version":
			_, _ = io.WriteString(w, serverPHPTestResponse)
		case "PUT " + serverPHPTestRoot + "cli-version":
			body := decodeBody(req)
			if body["php_version"] != "8.6" || len(body) != 1 {
				t.Error("wrong PHP default request")
			}
			defaults++
			w.WriteHeader(204)
		case "DELETE " + endpoint + "/42":
			removals++
			installed = false
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected PHP request %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_server_php_version.test"
	const initial = `
resource "laravelforge_server_php_version" "test" {
  organization = "test"
  server_id = 3
  version = "php86"
}
`
	updated := strings.Replace(initial, `version = "php86"`, "version = \"8.6\"\n  cli_default = true", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: initial, Check: acctest.TestCheckResourceAttr(rn, "patch_version", "8.6.1")},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/42"},
			{Config: updated, Check: acctest.TestCheckResourceAttr(rn, "version", "8.6")},
			{Config: strings.Replace(updated, "8.6", "9.9", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Unsupported PHP version")},
			{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if installations != 1 || defaults != 1 || removals != 1 || installed {
		t.Fatal("PHP alias migration unexpectedly reinstalled PHP or changed the wrong default")
	}
}

func TestServerPHPConfirmInstallationDefault(t *testing.T) {
	const endpoint = serverPHPTestRoot + "versions"
	for _, tc := range []struct {
		name   string
		status int
		warn   bool
	}{
		{"confirmed", 200, false},
		{"unavailable", 403, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":[]}`},
				serverAPIStep{"POST " + endpoint, `{"version":"php86","site_default":true}`, 202, serverPHPTestResponse},
				serverAPIStep{"GET " + endpoint + "/42", "", 200, serverPHPTestResponse},
				serverAPIStep{"GET " + serverPHPTestRoot + "site-version", "", tc.status, serverPHPTestResponse},
			)
			r := &serverPHPVersionResource{client: c}
			created := serverCreate(t, r, `{"organization":"test","server_id":3,"version":"8.6","site_default":true}`)
			checkServerDiags(t, created.Diagnostics)
			if (created.Diagnostics.WarningsCount() > 0) != tc.warn {
				t.Fatal("unexpected confirmation diagnostics")
			}
			var state serverPHPVersionResourceModel
			checkServerDiags(t, created.State.Get(t.Context(), &state))
			if state.ID.ValueInt64() != 42 || !state.SiteDefault.ValueBool() {
				t.Fatal("lost the installed version or requested default")
			}
		})
	}
}
