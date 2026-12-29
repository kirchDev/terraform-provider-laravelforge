package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	tfresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestSiteDeployKeyLifecycle(t *testing.T) {
	const endpoint = singletonPath + "/deploy-key"
	const active = `{"data":{"attributes":{"key":"ssh-ed25519 example"}}}`
	const absent = `{"data":{"attributes":{"key":null}}}`
	r := &siteDeployKeyResource{client: serverMockClient(t,
		serverAPIStep{"POST " + endpoint, "", 200, active},
		serverAPIStep{"GET " + endpoint, "", 200, absent},
		serverAPIStep{"GET " + endpoint, "", 200, active},
		serverAPIStep{"GET " + endpoint, "", 200, active},
		serverAPIStep{"GET " + endpoint, "", 200, absent},
		serverAPIStep{"DELETE " + endpoint, "", 204, ""},
		serverAPIStep{"DELETE " + endpoint, "", 404, ""},
	)}
	created := serverCreate(t, r, `{`+singletonID+`}`)
	checkServerDiags(t, created.Diagnostics)
	stateString(t, created.State, path.Root("key"), "ssh-ed25519 example")
	imported := serverImport(t, r, "test/7/9")
	if !created.State.Raw.Equal(imported.Raw) {
		t.Error("deploy key did not round-trip on import")
	}
	missing := tfresource.ReadResponse{State: created.State}
	r.Read(t.Context(), tfresource.ReadRequest{State: created.State}, &missing)
	checkServerDiags(t, missing.Diagnostics)
	if !missing.State.Raw.IsNull() {
		t.Error("a null key should remove the resource")
	}
	orgDelete(t, r, created.State)
	orgDelete(t, r, created.State)
}

func TestSitePushToDeployLifecycle(t *testing.T) {
	const endpoint = singletonPath + "/deployments/push-to-deploy"
	const site = "GET /api/orgs/test/sites/9"
	const off = `{"data":{"id":"9","relationships":{"server":{"data":{"id":"7"}}},"attributes":{"quick_deploy":false}}}`
	const on = `{"data":{"id":"9","relationships":{"server":{"data":{"id":"7"}}},"attributes":{"quick_deploy":true}}}`
	r := &sitePushToDeployResource{client: serverMockClient(t,
		serverAPIStep{site, "", 200, off},
		serverAPIStep{"POST " + endpoint, "", 202, ""},
		serverAPIStep{site, "", 200, on},
		serverAPIStep{site, "", 200, on},
		serverAPIStep{site, "", 200, on},
		serverAPIStep{site, "", 200, off},
		serverAPIStep{"DELETE " + endpoint, "", 202, ""},
		serverAPIStep{site, "", 200, off},
		serverAPIStep{site, "", 200, `{"data":{"id":"9","relationships":{"server":{"data":{"id":"7"}}},"attributes":{}}}`},
	)}
	created := serverCreate(t, r, `{`+singletonID+`}`)
	checkServerDiags(t, created.Diagnostics)
	already := serverCreate(t, r, `{`+singletonID+`}`)
	checkServerDiags(t, already.Diagnostics)
	imported := serverImport(t, r, "test/7/9")
	if !created.State.Raw.Equal(imported.Raw) {
		t.Error("push-to-deploy differs after import")
	}
	changed := tfresource.ReadResponse{State: imported}
	r.Read(t.Context(), tfresource.ReadRequest{State: imported}, &changed)
	checkServerDiags(t, changed.Diagnostics)
	if !changed.State.Raw.IsNull() {
		t.Error("disabled push-to-deploy remained in state")
	}
	orgDelete(t, r, created.State)
	invalid := serverCreate(t, r, `{`+singletonID+`}`)
	if !invalid.Diagnostics.HasError() {
		t.Error("missing quick_deploy attribute must not enable an unknown setting")
	}
}

func TestSiteConfigurationFiles(t *testing.T) {
	const nginx = singletonPath + "/nginx"
	const script = singletonPath + "/deployments/script"
	c := serverMockClient(t,
		serverAPIStep{"PUT " + nginx, `{"config":"example"}`, 202, ""},
		serverAPIStep{"GET " + nginx, "", 200, `{"data":{"attributes":{"content":"example\n"}}}`},
		serverAPIStep{"GET " + nginx, "", 200, `{"data":{"attributes":{"content":"changed"}}}`},
		serverAPIStep{"PUT " + script, `{"content":"# fixture one","auto_source":false}`, 200, `{"data":{"attributes":{"content":"# fixture one\r\n","auto_source":false}}}`},
		serverAPIStep{"GET " + script, "", 200, `{"data":{"attributes":{"content":"# fixture one\r\n","auto_source":false}}}`},
		serverAPIStep{"PUT " + script, `{"content":"# fixture two"}`, 200, `{"data":{"attributes":{"content":"# fixture two","auto_source":false}}}`},
		serverAPIStep{"GET " + script, "", 200, `{"data":{"attributes":{"content":"# fixture two","auto_source":false}}}`},
	)
	n := &siteNginxResource{client: c}
	first := serverCreate(t, n, `{`+singletonID+`,"config":"example"}`)
	checkServerDiags(t, first.Diagnostics)
	stateString(t, first.State, path.Root("config"), "example")
	stateString(t, serverImport(t, n, "test/7/9"), path.Root("config"), "changed")
	orgDelete(t, n, first.State)
	s := &siteDeployScriptResource{client: c}
	created := serverCreate(t, s, `{`+singletonID+`,"content":"# fixture one","auto_source":false}`)
	checkServerDiags(t, created.Diagnostics)
	stateString(t, created.State, path.Root("content"), "# fixture one")
	updated := serverUpdate(t, s, created.State, `{`+singletonID+`,"content":"# fixture two","auto_source":false}`, `{`+singletonID+`,"content":"# fixture two"}`)
	checkServerDiags(t, updated.Diagnostics)
	imported := serverImport(t, s, "test/7/9")
	if !updated.State.Raw.Equal(imported.Raw) {
		t.Error("updated deployment script differs after import")
	}
	orgDelete(t, s, imported)
}

func TestSiteCreateKeyContract(t *testing.T) {
	for _, test := range []struct {
		input string
		valid bool
	}{
		{`{}`, true},
		{`{"generate_deploy_key":false}`, true},
		{`{"generate_deploy_key":true}`, false},
		{`{"generate_deploy_key":false,"public_deploy_key":"x","private_deploy_key_wo":"example","private_deploy_key_wo_version":1}`, false},
		{`{"generate_deploy_key":true,"public_deploy_key":"x","private_deploy_key_wo":"example","private_deploy_key_wo_version":1}`, true},
	} {
		var config siteResourceModel
		d := serverConfig(t, &siteResource{}, test.input).Get(t.Context(), &config)
		checkServerDiags(t, d)
		config.validate(&d, false)
		if test.valid == d.HasError() {
			t.Errorf("unexpected deploy key validity, expected %t", test.valid)
		}
	}
}

func TestAccSiteHookAndHealthcheck(t *testing.T) {
	var mu sync.Mutex
	var writes []string
	hook := "https://example.test/initial"
	health := "https://example.test/existing"
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "PUT " + singletonPath + "/deployments/deploy-hook":
			writes = append(writes, "rotate")
			hook = "https://example.test/rotated"
			fallthrough
		case "GET " + singletonPath + "/deployments/deploy-hook":
			_, _ = fmt.Fprintf(w, `{"data":{"attributes":{"url":%q}}}`, hook)
		case "PUT " + singletonPath + "/healthcheck":
			var payload map[string]*string
			if json.NewDecoder(r.Body).Decode(&payload) != nil || len(payload) != 1 {
				t.Error("incorrect healthcheck body")
			}
			if value, present := payload["healthcheck_endpoint"]; !present {
				t.Error("missing healthcheck_endpoint")
			} else if value == nil {
				writes = append(writes, "clear")
				health = ""
			} else {
				writes = append(writes, "set")
				health = *value
			}
			w.WriteHeader(204)
		case "GET " + singletonPath + "/healthcheck":
			_, _ = fmt.Fprintf(w, `{"data":{"attributes":{"healthcheck_endpoint":%q}}}`, health)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const hookAddr = "laravelforge_site_deploy_hook.app"
	const healthAddr = "laravelforge_site_healthcheck.app"
	cfg := func(rotation, endpoint string) string {
		return fmt.Sprintf(`
resource "laravelforge_site_deploy_hook" "app" {
  organization = "test"
  server_id = 7
  site_id = 9
  %s
}
resource "laravelforge_site_healthcheck" "app" {
  organization = "test"
  server_id = 7
  site_id = 9
  %s
}`, rotation, endpoint)
	}
	endpoint := `healthcheck_endpoint = "https://example.test/health"`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("rotation_version = 0", ""), ExpectError: regexp.MustCompile("Invalid deployment hook revision")},
			{Config: cfg("", ""), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(hookAddr, "url", "https://example.test/initial"),
				resource.TestCheckResourceAttr(healthAddr, "healthcheck_endpoint", "https://example.test/existing"),
				resource.TestCheckResourceAttr(healthAddr, "clear_on_destroy", "false"),
			)},
			{ResourceName: healthAddr, ImportState: true, ImportStateVerify: true, ImportStateId: "test/7/9", ImportStateVerifyIdentifierAttribute: "site_id"},
			{Config: cfg("rotation_version = 1", endpoint), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(hookAddr, "url", "https://example.test/rotated"),
				resource.TestCheckResourceAttr(healthAddr, "clear_on_destroy", "true"),
			)},
			{Config: cfg("", ""), Check: resource.TestCheckResourceAttr(healthAddr, "clear_on_destroy", "false")},
			{ResourceName: hookAddr, ImportState: true, ImportStateVerify: true, ImportStateId: "test/7/9", ImportStateVerifyIdentifierAttribute: "site_id"},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 2 || !strings.Contains(strings.Join(writes, ","), "rotate") || health != "https://example.test/health" {
		t.Errorf("unexpected hook or healthcheck operations %v", writes)
	}
}

func TestHealthcheckDestroy(t *testing.T) {
	r := &siteHealthcheckResource{client: serverMockClient(t,
		serverAPIStep{"GET " + singletonPath + "/healthcheck", "", 200, `{"data":{"attributes":{"healthcheck_endpoint":"https://example.test/check"}}}`},
		serverAPIStep{"PUT " + singletonPath + "/healthcheck", `{"healthcheck_endpoint":null}`, 204, ""},
	)}
	state := serverImport(t, r, "test/7/9")
	orgDelete(t, r, state)
	checkServerDiags(t, state.SetAttribute(t.Context(), path.Root("clear_on_destroy"), types.BoolValue(true)))
	orgDelete(t, r, state)
}
func TestDeploymentScriptReadThroughNull(t *testing.T) {
	const endpoint = singletonPath + "/deployments/script"
	const config = `{` + singletonID + `,"content":"# fixture one","auto_source":true}`
	const body = `{"content":"# fixture one","auto_source":true}`
	const empty = `{"data":{"attributes":{"content":null,"auto_source":true}}}`
	r := &siteDeployScriptResource{client: serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, body, 200, empty},
		serverAPIStep{"GET " + endpoint, "", 200, empty},
		serverAPIStep{"GET " + endpoint, "", 200, empty},
		serverAPIStep{"PUT " + endpoint, `{"content":"# fixture one"}`, 200, `{"data":{"attributes":{"content":"# synthetic-private-output","auto_source":true}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, empty},
		serverAPIStep{"PUT " + endpoint, `{"content":"# fixture one"}`, 200, `{"data":{"attributes":{"content":"# fixture one","auto_source":false}}}`},
	)}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	stateString(t, created.State, path.Root("content"), "# fixture one")
	refreshed := tfresource.ReadResponse{State: created.State}
	r.Read(t.Context(), tfresource.ReadRequest{State: created.State}, &refreshed)
	checkServerDiags(t, refreshed.Diagnostics)
	var content types.String
	checkServerDiags(t, refreshed.State.GetAttribute(t.Context(), path.Root("content"), &content))
	if !content.IsNull() {
		t.Fatal("remote script removal was hidden")
	}
	for range 2 {
		updated := serverUpdate(t, r, refreshed.State, config)
		if !updated.Diagnostics.HasError() || strings.Contains(updated.Diagnostics.Errors()[0].Detail(), "synthetic-private-output") {
			t.Fatal("unconfirmed deployment script update was accepted or its content was disclosed")
		}
	}
}

func TestSiteNginxConfigurationUpdates(t *testing.T) {
	for _, domain := range []bool{false, true} {
		t.Run(fmt.Sprintf("domain=%t", domain), func(t *testing.T) {
			endpoint := singletonPath + "/nginx"
			args := singletonID
			if domain {
				endpoint = singletonPath + "/domains/5/nginx"
				args += `,"domain_record_id":5`
			}
			c := serverMockClient(t,
				serverAPIStep{"PUT " + endpoint, `{"config":"original"}`, 202, ""},
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"original\n"}}}`},
				serverAPIStep{"PUT " + endpoint, `{"config":"changed"}`, 202, ""},
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"original\n"}}}`},
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"changed\n"}}}`},
			)
			var r tfresource.Resource = &siteNginxResource{client: c}
			if domain {
				r = &siteDomainNginxResource{client: c}
			}
			first := serverCreate(t, r, `{`+args+`,"config":"original"}`)
			checkServerDiags(t, first.Diagnostics)
			updated := serverUpdate(t, r, first.State, `{`+args+`,"config":"changed"}`)
			checkServerDiags(t, updated.Diagnostics)
			stateString(t, updated.State, path.Root("config"), "changed")
			if domain {
				stateString(t, updated.State, path.Root("content"), "changed\n")
			}
			orgDelete(t, r, updated.State)
		})
	}
}
