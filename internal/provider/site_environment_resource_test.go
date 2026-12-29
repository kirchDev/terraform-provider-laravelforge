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

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	tfresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

const singletonID = `"organization":"test","server_id":7,"site_id":9`
const singletonPath = "/api/orgs/test/servers/7/sites/9"

func TestEnvironmentValidation(t *testing.T) {
	for _, test := range []struct {
		input string
		valid bool
	}{
		{`{}`, false},
		{`{"environment":"APP=true"}`, true},
		{`{"environment":"APP=true","encryption_key":"test-key","encryption_key_wo":"example","encryption_key_wo_version":1}`, false},
		{`{"environment":"APP=true","environment_wo":"example","environment_wo_version":1}`, false},
		{`{"environment_wo":"example"}`, false},
		{`{"environment_wo":"example","environment_wo_version":0}`, false},
		{`{"environment_wo":"example","environment_wo_version":1,"encryption_key_wo":"test-key"}`, false},
		{`{"environment_wo":"example","environment_wo_version":1,"encryption_key_wo":"test-key","encryption_key_wo_version":1}`, true},
	} {
		r := &siteEnvironmentResource{}
		var resp tfresource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), tfresource.ValidateConfigRequest{Config: serverConfig(t, r, test.input)}, &resp)
		if resp.Diagnostics.HasError() == test.valid {
			t.Errorf("wrong validity, expected %t", test.valid)
		}
	}
	unknown := siteEnvironmentResourceModel{EnvironmentWO: types.StringUnknown(), EnvironmentWOVersion: types.Int64Value(1)}
	var d diag.Diagnostics
	unknown.validate(&d)
	checkServerDiags(t, d)
}

func TestEnvironmentReadbackAndDrift(t *testing.T) {
	const endpoint = singletonPath + "/environment"
	const config = `{` + singletonID + `,"environment":"APP=true","cache":false,"queues":true,"encryption_key":"example-key"}`
	const before = `{"data":{"attributes":{"content":"APP=old"}}}`
	const current = `{"data":{"attributes":{"content":"APP=true\r\n"}}}`
	r := &siteEnvironmentResource{client: serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"environment":"APP=true","cache":false,"queues":true,"encryption_key":"example-key"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, before},
		serverAPIStep{"GET " + endpoint, "", 200, current},
		serverAPIStep{"GET " + endpoint, "", 200, before},
		serverAPIStep{"GET " + endpoint, "", 200, current},
		serverAPIStep{"GET " + endpoint, "", 200, current},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{}}}`},
		serverAPIStep{"GET " + endpoint, "", 404, ""},
	)}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	stateString(t, created.State, path.Root("environment"), "APP=true")
	stateString(t, created.State, path.Root("content"), "APP=true\r\n")
	changed := tfresource.ReadResponse{State: created.State}
	r.Read(t.Context(), tfresource.ReadRequest{State: created.State}, &changed)
	checkServerDiags(t, changed.Diagnostics)
	stateString(t, changed.State, path.Root("environment"), "APP=old")
	imported := serverImport(t, r, "test/7/9")
	if strings.Contains(imported.Raw.String(), "APP=") {
		t.Error("imported environment persisted server data")
	}
	data := serverDataRead(t, &siteEnvironmentDataSource{client: r.client}, `{`+singletonID+`}`)
	stateString(t, data, path.Root("content"), "APP=true\r\n")
	missing := tfresource.ReadResponse{State: created.State}
	r.Read(t.Context(), tfresource.ReadRequest{State: created.State}, &missing)
	if !missing.Diagnostics.HasError() {
		t.Error("absent content silently erased the configured environment")
	}
	removed := tfresource.ReadResponse{State: created.State}
	r.Read(t.Context(), tfresource.ReadRequest{State: created.State}, &removed)
	checkServerDiags(t, removed.Diagnostics)
	if !removed.State.Raw.IsNull() {
		t.Error("missing site remained in state")
	}
}

func TestEnvironmentWriteOnlyDriftGuard(t *testing.T) {
	const endpoint = singletonPath + "/environment"
	r := &siteEnvironmentResource{client: serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"environment":"APP=one","encryption_key":"original"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"APP=one"}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"APP=unexpected"}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"APP=one"}}}`},
		serverAPIStep{"PUT " + endpoint, `{"environment":"APP=one","encryption_key":null}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"APP=one"}}}`},
	)}
	const input = `{` + singletonID + `,"environment_wo_version":1`
	const plan = input + `,"encryption_key_wo_version":1}`
	const cfg = input + `,"environment_wo":"APP=one","encryption_key_wo_version":1,"encryption_key_wo":"original"}`
	created := serverCreate(t, r, plan, cfg)
	checkServerDiags(t, created.Diagnostics)
	if strings.Contains(created.State.Raw.String(), "APP=one") || strings.Contains(created.State.Raw.String(), "original") {
		t.Error("write-only environment leaked into state")
	}
	changed := serverUpdate(t, r, created.State, input+`,"cache":false}`, strings.Replace(cfg, "}", `,"cache":false}`, 1))
	if !changed.Diagnostics.HasError() || strings.Contains(fmt.Sprint(changed.Diagnostics), "APP=") {
		t.Error("unversioned drift must stop an unrelated write without exposing the file")
	}
	removed := serverUpdate(t, r, created.State, input+`}`, input+`,"environment_wo":"APP=one"}`)
	checkServerDiags(t, removed.Diagnostics)
}

func TestAccSiteEnvironmentWriteOnly(t *testing.T) {
	var mu sync.Mutex
	content := "APP=initial"
	writes := 0
	expected := []map[string]any{
		{"environment": "APP=one", "encryption_key": "example-key", "queues": false},
		{"environment": "APP=two", "queues": false},
		{"environment": "APP=two\n", "encryption_key": "example-other", "queues": false},
	}
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		if r.URL.Path != singletonPath+"/environment" {
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		switch r.Method {
		case "GET":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"type": "environment", "attributes": map[string]any{"content": strings.TrimSuffix(content, "\n") + "\n"}}})
		case "PUT":
			var body map[string]any
			if json.NewDecoder(r.Body).Decode(&body) != nil || writes >= len(expected) || !reflect.DeepEqual(expected[writes], body) {
				t.Errorf("unexpected environment write %d", writes+1)
				w.WriteHeader(422)
				return
			}
			content = body["environment"].(string)
			writes++
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected method %s", r.Method)
			w.WriteHeader(405)
		}
	}))
	const address = "laravelforge_site_environment.app"
	config := func(args string) string {
		return `
resource "laravelforge_site_environment" "app" {
  organization = "test"
  server_id = 7
  site_id = 9
  queues = false
  ` + args + `
}`
	}
	wo := func(file, key string, fileVersion, keyVersion int) string {
		return config(fmt.Sprintf(`environment_wo = %q
  environment_wo_version = %d
  encryption_key_wo = %q
  encryption_key_wo_version = %d`, file, fileVersion, key, keyVersion))
	}
	private := resource.ComposeAggregateTestCheckFunc(
		resource.TestCheckNoResourceAttr(address, "environment"),
		resource.TestCheckNoResourceAttr(address, "content"),
		resource.TestCheckNoResourceAttr(address, "encryption_key"),
		resource.TestCheckNoResourceAttr(address, "environment_wo"),
		resource.TestCheckNoResourceAttr(address, "encryption_key_wo"),
	)
	update := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: config(`environment_wo = "APP=one"`), ExpectError: regexp.MustCompile("Invalid write-only setting")},
			{Config: config(`environment = "APP=one"
  encryption_key = "example-key"`), Check: resource.TestCheckResourceAttr(address, "content", "APP=one\n")},
			{Config: wo("APP=one", "example-key", 1, 1), ConfigPlanChecks: update, Check: private},
			{Config: wo("APP=two", "example-key", 1, 1), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: wo("APP=two", "example-key", 2, 1), ConfigPlanChecks: update, Check: private},
			{Config: wo("APP=two", "example-other", 2, 2), ConfigPlanChecks: update, Check: private},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateId: "test/7/9", ImportStateVerifyIdentifierAttribute: "site_id", ImportStateVerifyIgnore: []string{"queues", "environment_wo_version", "encryption_key_wo_version"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != len(expected) {
		t.Fatalf("expected %d authorized writes, got %d", len(expected), writes)
	}
}
