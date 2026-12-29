package provider

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

const testDomainPath = testForgeSitePath + "/domains/33"
const testSiteFields = `{"organization":"test","server_id":11,"site_id":22,`

func TestSiteDomainActions(t *testing.T) {
	const domain = `{"data":{"id":"33","attributes":{"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false,`
	const disabled = domain + `"type":"alias","status":"disabled"}}}`
	const enabled = domain + `"type":"alias","status":"enabled"}}}`
	const promoted = domain + `"type":"primary","status":"enabled"}}}`
	const final = domain + `"type":"primary","status":"disabled"}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + testForgeSitePath + "/domains", `{"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false}`, 202, `{"data":{"id":"33"}}`},
		serverAPIStep{"GET " + testDomainPath, "", 200, domain + `"type":"alias","status":"pending"}}}`},
		serverAPIStep{"GET " + testDomainPath, "", 200, disabled},
		serverAPIStep{"POST " + testDomainPath + "/actions", `{"action":"enable"}`, 202, ""},
		serverAPIStep{"GET " + testDomainPath, "", 200, domain + `"type":"alias","status":"enabling"}}}`},
		serverAPIStep{"GET " + testDomainPath, "", 200, enabled},
		serverAPIStep{"POST " + testDomainPath + "/actions", `{"action":"mark-as-primary","update_wordpress_urls":true}`, 202, ""},
		serverAPIStep{"GET " + testDomainPath, "", 200, promoted},
		serverAPIStep{"GET " + testDomainPath, "", 200, promoted},
		serverAPIStep{"POST " + testDomainPath + "/actions", `{"action":"disable"}`, 202, ""},
		serverAPIStep{"GET " + testDomainPath, "", 200, final},
		serverAPIStep{"GET " + testDomainPath, "", 200, enabled},
		serverAPIStep{"GET " + testDomainPath, "", 200, enabled},
		serverAPIStep{"GET " + testDomainPath, "", 200, enabled},
		serverAPIStep{"DELETE " + testDomainPath, "", 204, ""},
		serverAPIStep{"GET " + testDomainPath, "", 200, domain + `"type":"alias","status":"removing"}}}`},
		serverAPIStep{"GET " + testDomainPath, "", 404, ""},
	)
	r := &siteDomainResource{client: c}
	const fields = `"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false,"primary":true,"update_wordpress_urls":true,`
	created := serverCreate(t, r, testSiteFields+fields+`"enabled":true}`)
	checkServerDiags(t, created.Diagnostics)
	var m siteDomainResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.Type.ValueString() != "primary" || !m.Enabled.ValueBool() || !m.Primary.ValueBool() {
		t.Fatal("domain was not activated and promoted")
	}
	update := serverUpdate(t, r, created.State, testSiteFields+fields+`"id":33,"enabled":false}`)
	checkServerDiags(t, update.Diagnostics)
	checkServerDiags(t, update.State.Get(t.Context(), &m))
	if m.Status.ValueString() != "disabled" || m.Enabled.ValueBool() {
		t.Fatal("domain was not disabled")
	}
	refresh := resource.ReadResponse{State: update.State}
	r.Read(t.Context(), resource.ReadRequest{State: update.State}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	checkServerDiags(t, refresh.State.Get(t.Context(), &m))
	if m.Primary.ValueBool() || !m.Enabled.ValueBool() {
		t.Fatal("domain drift was not reflected in state")
	}
	imported := serverImport(t, r, "test/11/22/33")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.Primary.IsNull() || !m.Enabled.IsNull() || !m.UpdateWordPressURLs.IsNull() || m.Name.ValueString() != "example.test" {
		t.Fatal("import must leave actions unmanaged")
	}
	data := serverDataRead(t, &siteDomainDataSource{client: c}, testSiteFields+`"id":33}`)
	var observed siteDomainDataSourceModel
	checkServerDiags(t, data.Get(t.Context(), &observed))
	if observed.Primary.ValueBool() || !observed.Enabled.ValueBool() {
		t.Fatal("domain role or status not mapped")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestSiteDomainActionFailure(t *testing.T) {
	const name = `"name":"example.test","www_redirect_type":"none"`
	r := &siteDomainResource{client: serverMockClient(t,
		serverAPIStep{"POST " + testForgeSitePath + "/domains", `{` + name + `,"allow_wildcard_subdomains":false}`, 202, `{"data":{"id":"33"}}`},
		serverAPIStep{"GET " + testDomainPath, "", 200, `{"data":{"id":"33","attributes":{` + name + `,"type":"alias","status":"enabled"}}}`},
		serverAPIStep{"POST " + testDomainPath + "/actions", `{"action":"mark-as-primary"}`, 403, `{"message":"blocked"}`},
	)}
	response := serverCreate(t, r, testSiteFields+name+`,"primary":true}`)
	if !response.Diagnostics.HasError() {
		t.Fatal("domain action error ignored")
	}
	var state siteDomainResourceModel
	checkServerDiags(t, response.State.Get(t.Context(), &state))
	if state.ID.ValueInt64() != 33 {
		t.Fatal("new domain identity missing after action failure")
	}
	for _, bad := range []string{`"primary":false`, `"update_wordpress_urls":true`, `"www_redirect_type":"neither"`} {
		var out resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, testSiteFields+name+","+bad+"}")}, &out)
		if !out.Diagnostics.HasError() {
			t.Errorf("configuration accepted %s", bad)
		}
	}
}

func TestSiteDomainNginxImportAndDrift(t *testing.T) {
	const item = testDomainPath + "/nginx"
	const initial = `{"data":{"id":"33","attributes":{"content":"old\n"}}}`
	const updated = `{"data":{"id":"33","attributes":{"content":"new\n"}}}`
	c := serverMockClient(t,
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"PUT " + item, `{"config":"new"}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, updated},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"GET " + item, "", 200, initial},
	)
	r := &siteDomainNginxResource{client: c}
	imported := serverImport(t, r, "test/11/22/33")
	var m siteDomainNginxResourceModel
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if m.Config.ValueString() != "old\n" || !m.Content.Equal(m.Config) {
		t.Fatal("import did not recover nginx configuration")
	}
	resp := serverUpdate(t, r, imported, testSiteFields+`"domain_record_id":33,"config":"new"}`)
	checkServerDiags(t, resp.Diagnostics)
	checkServerDiags(t, resp.State.Get(t.Context(), &m))
	if m.Config.ValueString() != "new" || m.Content.ValueString() != "new\n" {
		t.Fatal("configuration spelling was not preserved")
	}
	read := resource.ReadResponse{State: resp.State}
	r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &read)
	checkServerDiags(t, read.Diagnostics)
	checkServerDiags(t, read.State.Get(t.Context(), &m))
	if m.Config.ValueString() != "old\n" {
		t.Fatal("nginx drift missing")
	}
	var data siteDomainNginxDataSourceModel
	checkServerDiags(t, serverDataRead(t, &siteDomainNginxDataSource{client: c}, testSiteFields+`"domain_record_id":33}`).Get(t.Context(), &data))
	if !m.Content.Equal(data.Content) {
		t.Fatal("different nginx observations")
	}
}

func TestAccSiteDomainActions(t *testing.T) {
	var mu sync.Mutex
	kind, status, redirect := "alias", "enabled", "none"
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "POST " + testForgeSitePath + "/domains":
			requireSiteBody(t, req, `{"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false}`)
			writeJSONAPI(w, 202, "33", "domainRecords", nil)
		case "GET " + testDomainPath:
			if status == "removed" {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, "33", "domainRecords", map[string]any{"name": "example.test", "type": kind, "status": status, "www_redirect_type": redirect, "allow_wildcard_subdomains": false})
		case "PATCH " + testDomainPath:
			requireSiteBody(t, req, `{"www_redirect_type":"to-www","allow_wildcard_subdomains":false}`)
			redirect = "to-www"
			w.WriteHeader(200)
		case "POST " + testDomainPath + "/actions":
			if kind == "alias" {
				requireSiteBody(t, req, `{"action":"mark-as-primary","update_wordpress_urls":false}`)
				kind = "primary"
			} else {
				requireSiteBody(t, req, `{"action":"disable"}`)
				status = "disabled"
			}
			w.WriteHeader(202)
		case "DELETE " + testDomainPath:
			status = "removed"
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected domain request %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_site_domain.test"
	const initial = `
resource "laravelforge_site_domain" "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  name = "example.test"
  www_redirect_type = "none"
  primary = true
  update_wordpress_urls = false
  enabled = true
}
`
	changed := strings.Replace(initial, `"none"`, `"to-www"`, 1)
	inPlace := acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: initial, Check: acctest.TestCheckResourceAttr(rn, "type", "primary")},
			{Config: changed, ConfigPlanChecks: inPlace, Check: acctest.TestCheckResourceAttr(rn, "www_redirect_type", "to-www")},
			{Config: strings.Replace(changed, "enabled = true", "enabled = false", 1), ConfigPlanChecks: inPlace, Check: acctest.TestCheckResourceAttr(rn, "status", "disabled")},
			{ResourceName: rn, ImportState: true, ImportStateId: "test/11/22/33", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"enabled", "primary", "update_wordpress_urls"}},
		},
	})
}

func TestSiteDomainInvalidScopeAndMismatchedRead(t *testing.T) {
	r := &siteDomainResource{client: serverMockClient(t, serverAPIStep{"GET " + testDomainPath, "", 200, `{"data":{"id":"99","attributes":{"type":"primary"}}}`})}
	for _, cfg := range []string{
		`{"organization":"test","server_id":0,"site_id":22,"id":33}`,
		`{"organization":"test","server_id":11,"site_id":22,"id":0}`,
		`{"organization":"../org","server_id":11,"site_id":22,"id":33}`,
	} {
		state := tfsdk.State(serverPlan(t, r, cfg))
		var removed resource.DeleteResponse
		r.Delete(t.Context(), resource.DeleteRequest{State: state}, &removed)
		if !removed.Diagnostics.HasError() {
			t.Error("unsafe domain identity accepted for deletion")
		}
	}
	state := tfsdk.State(serverPlan(t, r, testSiteFields+`"id":33}`))
	read := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &read)
	if !read.Diagnostics.HasError() || read.State.Raw.IsNull() {
		t.Error("a mismatched domain response was treated as a successful read or disappearance")
	}
}

func TestSiteDomainDeleteConfirmation(t *testing.T) {
	for _, test := range []struct {
		name  string
		steps []serverAPIStep
		fail  bool
	}{
		{"absent", []serverAPIStep{{"DELETE " + testDomainPath, "", 404, ""}}, false},
		{"denied", []serverAPIStep{{"DELETE " + testDomainPath, "", 403, ""}}, true},
		{"confirmation denied", []serverAPIStep{{"DELETE " + testDomainPath, "", 204, ""}, {"GET " + testDomainPath, "", 403, ""}}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			r := &siteDomainResource{client: serverMockClient(t, test.steps...)}
			state := tfsdk.State(serverPlan(t, r, testSiteFields+`"id":33}`))
			var resp resource.DeleteResponse
			r.Delete(t.Context(), resource.DeleteRequest{State: state}, &resp)
			if resp.Diagnostics.HasError() != test.fail {
				t.Fatal("unexpected delete diagnostics")
			}
		})
	}
}
