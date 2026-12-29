package provider

import (
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestSecurityRuleCredentials(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/4/security-rules"
	const createdResponse = `{"data":{"id":"62","attributes":{"name":"private","path":"/admin","status":"installed"}}}`
	const updatedResponse = `{"data":{"id":"62","attributes":{"name":"private","path":null,"status":"installed"}}}`
	r := &securityRuleResource{client: serverMockClient(t,
		serverAPIStep{"POST " + endpoint, `{"name":"private","path":"/admin","credentials":[{"username":"first","password":"one"},{"username":"next","password":"two"}]}`, 202, createdResponse},
		serverAPIStep{"GET " + endpoint + "/62", "", 200, createdResponse},
		serverAPIStep{"PUT " + endpoint + "/62", `{"name":"private","path":null,"credentials":[{"username":"next"},{"username":"first"}]}`, 202, ""},
		serverAPIStep{"GET " + endpoint + "/62", "", 200, createdResponse}, // previous installed rule
		serverAPIStep{"GET " + endpoint + "/62", "", 200, updatedResponse},
		serverAPIStep{"PUT " + endpoint + "/62", `{"name":"private","credentials":[{"username":"next","password":"changed"},{"username":"first"}]}`, 202, ""},
		serverAPIStep{"GET " + endpoint + "/62", "", 200, updatedResponse},
		serverAPIStep{"GET " + endpoint + "/62", "", 200, updatedResponse},
		serverAPIStep{"PUT " + endpoint + "/62", `{"name":"private","credentials":[{"username":"first"}]}`, 422, `{"message":"sensitive-validation-text"}`},
	)}
	const config = `{"organization":"test","server_id":3,"site_id":4,"name":"private",`
	const plan = config + `"id":62,`
	const initial = `"path":"/admin","credentials":[{"username":"first"},{"username":"next","password_version":1}]}`
	created := serverCreate(t, r, config+initial, config+`"path":"/admin","credentials":[{"username":"first","password":"one"},{"username":"next","password_version":1,"password":"two"}]}`)
	checkServerDiags(t, created.Diagnostics)
	if strings.Contains(created.State.Raw.String(), `"two"`) || strings.Contains(created.State.Raw.String(), `"one"`) {
		t.Fatal("write-only credential persisted in state")
	}
	const reordered = `"credentials":[{"username":"next","password_version":1},{"username":"first"}]}`
	updated := serverUpdate(t, r, created.State, plan+reordered, config+`"credentials":[{"username":"next","password_version":1,"password":"two"},{"username":"first","password":"one"}]}`)
	checkServerDiags(t, updated.Diagnostics)
	const rotate = `"credentials":[{"username":"next","password_version":2`
	const omit = `},{"username":"first"}]}`
	rotated := serverUpdate(t, r, updated.State, plan+rotate+omit, config+rotate+`,"password":"changed"`+omit)
	checkServerDiags(t, rotated.Diagnostics)
	imported := serverImport(t, r, "test/3/4/62")
	var m securityRuleResourceModel
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.Credentials.IsNull() || !m.Path.IsNull() {
		t.Fatal("import invented a protected path or credentials")
	}
	failure := serverUpdate(t, r, imported, plan+`"credentials":[{"username":"first"}]}`)
	if !failure.Diagnostics.HasError() || strings.Contains(failure.Diagnostics.Errors()[0].Detail(), "sensitive-validation-text") {
		t.Fatal("expected a safe API error")
	}
}

func TestSecurityRuleValidation(t *testing.T) {
	r := &securityRuleResource{client: serverMockClient(t)}
	ctx := t.Context()
	for _, value := range []string{
		`null`, `[]`, `[null]`, `[{"username":"test"}]`, `[{"username":"test","password":"one"},{"username":"test","password":"two"}]`,
		`[{"username":"test","password_version":1}]`,
		`[{"username":"test","password":"one","password_version":0}]`,
	} {
		config := `{"organization":"test","server_id":3,"site_id":4,"name":"private","credentials":` + value + `}`
		p := serverPlan(t, r, config)
		var resp resource.ModifyPlanResponse
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: p, Config: serverConfig(t, r, config), State: tfsdk.State(serverPlan(t, r, "null"))}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Error("expected invalid credentials to be rejected before the request")
		}
	}
	const existing = `{"organization":"test","server_id":3,"site_id":4,"name":"private","id":9}`
	state := serverPlan(t, r, strings.Replace(existing, `"id":9`, `"id":9,"path":"/"`, 1))
	var legacy resource.ModifyPlanResponse
	r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: state, Config: serverConfig(t, r, existing), State: tfsdk.State(state)}, &legacy)
	checkServerDiags(t, legacy.Diagnostics)
	for _, cfg := range []string{
		`{"organization":"test","server_id":3,"site_id":5,"name":"private","credentials":[{"username":"app"}]}`,
		`{"organization":"test","server_id":4,"site_id":4,"name":"private"}`,
	} {
		var replaced resource.ModifyPlanResponse
		r.ModifyPlan(ctx, resource.ModifyPlanRequest{Plan: serverPlan(t, r, cfg), Config: serverConfig(t, r, cfg), State: tfsdk.State(state)}, &replaced)
		if !replaced.Diagnostics.HasError() {
			t.Fatal("replacement without passwords passed planning")
		}
	}
}

func TestAccSecurityRuleCredentials(t *testing.T) {
	newMockForge(t, mockOpts{
		typeName: "securityRules",
		defaults: map[string]any{"status": "installed"},
		onRead:   func(attrs map[string]any) { delete(attrs, "credentials") },
	})
	const rn = "laravelforge_security_rule.test"
	const config = `
resource "laravelforge_security_rule" "test" {
  organization = "test"
  server_id = 3
  site_id = 4
  name = "private"
  path = "/admin"
  credentials = [
    { username = "one", password = "mock-password" },
    { username = "two", password = "mock-wo", password_version = 1 }
  ]
}
`
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []acctest.TestStep{
			{Config: config, Check: acctest.ComposeAggregateTestCheckFunc(
				acctest.TestCheckResourceAttr(rn, "credentials.#", "2"),
				acctest.TestCheckNoResourceAttr(rn, "credentials.0.password"),
				acctest.TestCheckNoResourceAttr(rn, "credentials.1.password"),
			)},
			{Config: strings.Replace(config, `username = "one", password = "mock-password"`, `username = "new"`, 1), ExpectError: regexp.MustCompile("Missing password for new credential")},
			{Config: strings.ReplaceAll(config, "/admin", "/restricted"), Check: acctest.TestCheckResourceAttr(rn, "path", "/restricted")},
			{ResourceName: rn, ImportState: true, ImportStateId: "test/3/4/1", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"credentials"}},
		},
	})
}
