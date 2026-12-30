package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestSiteComposerCredentialSecrets(t *testing.T) {
	const base = testForgeSitePath + "/composer/credentials"
	const item = base + "/repo.test%2Fvendor%3Fkey"
	const repository = `"repository":"repo.test/vendor?key",`
	const initial = `{"data":{"id":"b","attributes":{"repository":"repo.test/vendor?key","username":"user","password":"***"}}}`
	const final = `{"data":{"id":"b","attributes":{"repository":"repo.test/vendor?key","username":"new","password":"remote-value"}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, `{` + repository + `"username":"user","password":"configured"}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"PUT " + item, `{` + repository + `"username":"new","password":"secret-value"}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, final},
		serverAPIStep{"GET " + item, "", 200, final},
		serverAPIStep{"GET " + item, "", 200, final},
		serverAPIStep{"PUT " + item, `{` + repository + `"username":"new","password":"invalid-value"}`, 422, `{"error":"invalid-value"}`},
		serverAPIStep{"DELETE " + item, "", 404, ""},
	)
	r := &siteComposerCredentialResource{client: c}
	created := serverCreate(t, r, testSiteFields+repository+`"username":"user","password":"configured"}`)
	checkServerDiags(t, created.Diagnostics)
	var m siteComposerCredentialResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.Password.ValueString() != "configured" {
		t.Fatal("configured password replaced by a mask")
	}
	const update = testSiteFields + repository + `"username":"new","password_wo_version":1`
	updated := serverUpdate(t, r, created.State, update+"}", update+`,"password_wo":"secret-value"}`)
	checkServerDiags(t, updated.Diagnostics)
	if strings.Contains(updated.State.Raw.String(), "-value") {
		t.Fatal("a secret was copied into resource state")
	}
	imported := serverImport(t, r, "test/11/22/repo.test/vendor?key")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.Password.IsNull() || !m.PasswordWO.IsNull() || m.Username.ValueString() != "new" {
		t.Fatal("invalid import or password copied into state")
	}
	var data siteComposerCredentialDataSourceModel
	checkServerDiags(t, serverDataRead(t, &siteComposerCredentialDataSource{client: c}, testSiteFields+`"repository":"repo.test/vendor?key"}`).Get(t.Context(), &data))
	if data.Username.ValueString() != "new" || data.Password.ValueString() != "remote-value" {
		t.Fatal("credential data source omitted a returned field")
	}
	const retry = testSiteFields + repository + `"username":"new","password_wo_version":2`
	failed := serverUpdate(t, r, updated.State, retry+"}", retry+`,"password_wo":"invalid-value"}`)
	if !failed.Diagnostics.HasError() || strings.Contains(failed.Diagnostics.Errors()[0].Detail(), "invalid-value") {
		t.Fatal("credential error missing or leaked the password")
	}
	var resp resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &resp)
	checkServerDiags(t, resp.Diagnostics)
}

func TestSiteComposerCredentialAndCertificateProtocol(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, config string
		wo           bool
	}{
		{"site_npm_credential", testSiteFields + `"registry":"npm.test","token":"mock-secret"}`, false},
		{"site_npm_credential", testSiteFields + `"registry":"npm.test","token_wo":"mock-secret","token_wo_version":1}`, true},
		{"site_composer_credential", testSiteFields + `"repository":"repo.test","username":"test","password":"mock-secret"}`, false},
		{"site_composer_credential", testSiteFields + `"repository":"repo.test","username":"test","password_wo":"mock-secret","password_wo_version":1}`, true},
		{"ssl_certificate", testCertificateFields + `"type":"existing","key":"mock-secret","certificate":"mock-chain"}`, false},
		{"ssl_certificate", testCertificateFields + `"type":"existing","existing_certificate":{"key":"mock-secret","certificate":"mock-chain"}}`, false},
		{"ssl_certificate", testCertificateFields + `"type":"existing","existing_certificate_wo":{"key":"mock-secret","certificate":"mock-chain"},"existing_certificate_wo_version":1}`, true},
	} {
		for _, allowed := range []bool{false, true} {
			out, err := server.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName:           "laravelforge_" + tc.name,
				Config:             &tfprotov6.DynamicValue{JSON: []byte(tc.config)},
				ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: allowed},
			})
			if err != nil {
				t.Fatal(err)
			}
			hasError := false
			for _, d := range out.Diagnostics {
				if strings.Contains(d.Summary+d.Detail, "mock-secret") {
					t.Fatal("secret leaked through provider diagnostics")
				}
				hasError = hasError || d.Severity == tfprotov6.DiagnosticSeverityError
			}
			if hasError != (tc.wo && !allowed) {
				t.Errorf("%s write-only=%t allowed=%t: %v", tc.name, tc.wo, allowed, out.Diagnostics)
			}
		}
	}
}

// Exercise in-place migration from sensitive input to write-only input
// through the registered provider, including a rotation and a stable plan.
func TestAccSiteComposerCredentialAndNpm(t *testing.T) {
	for _, tc := range []struct{ api, identity, secret, extra, extraJSON string }{
		{"composer", "repository", "password", `username = "user"`, `"username":"user",`},
		{"npm", "registry", "token", `scopes = ["@awesome.me"]`, `"scopes":["@awesome.me"],`},
	} {
		t.Run(tc.api, func(t *testing.T) {
			base := testForgeSitePath + "/" + tc.api + "/credentials"
			item := base + "/pkg.test"
			var mu sync.Mutex
			var writes int
			exists := false
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch req.Method + " " + req.URL.Path {
				case "POST " + base, "PUT " + item:
					if (req.Method == "POST") == exists {
						t.Errorf("unexpected credential operation %s", req.Method)
					}
					writes++
					want := "original"
					if writes == 3 {
						want = "rotated"
					}
					requireSiteBody(t, req, fmt.Sprintf(`{%s%q:"pkg.test",%q:%q}`, tc.extraJSON, tc.identity, tc.secret, want))
					exists = true
					w.WriteHeader(202)
				case "GET " + item:
					if !exists {
						w.WriteHeader(404)
						return
					}
					_, _ = fmt.Fprintf(w, `{"data":{"id":"mock","attributes":{%s%q:"pkg.test",%q:"***"}}}`, tc.extraJSON, tc.identity, tc.secret)
				case "DELETE " + item:
					exists = false
					w.WriteHeader(202)
				default:
					t.Errorf("unexpected credential request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			resourceType := "laravelforge_site_" + tc.api + "_credential"
			rn := resourceType + ".test"
			adoptedName := "pkg.test"
			if tc.api == "npm" {
				adoptedName = "https://pkg.test/"
			}
			cfg := func(secret string, revision int) string {
				name := "pkg.test"
				if revision > 0 {
					name = adoptedName
				}
				field := fmt.Sprintf("%s = %q", tc.secret, secret)
				if revision > 0 {
					field = fmt.Sprintf("%s_wo = %q\n  %s_wo_version = %d", tc.secret, secret, tc.secret, revision)
				}
				return fmt.Sprintf(`
resource %q "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  %s = %q
  %s
  %s
}
`, resourceType, tc.identity, name, tc.extra, field)
			}
			inPlace := acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}
			noSecrets := acctest.ComposeAggregateTestCheckFunc(acctest.TestCheckNoResourceAttr(rn, tc.secret), acctest.TestCheckNoResourceAttr(rn, tc.secret+"_wo"))
			acctest.Test(t, acctest.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
				Steps: []acctest.TestStep{
					{Config: cfg("original", 0)},
					{Config: cfg("original", 1), ConfigPlanChecks: inPlace, Check: noSecrets},
					{Config: cfg("rotated", 2), ConfigPlanChecks: inPlace, Check: noSecrets},
					{Config: cfg("ignored", 2), PlanOnly: true, ExpectNonEmptyPlan: false},
					{ResourceName: rn, ImportState: true, ImportStateId: "test/11/22/" + adoptedName, ImportStateVerify: true, ImportStateVerifyIgnore: []string{tc.secret + "_wo_version"}},
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if writes != 3 || exists {
				t.Errorf("expected 3 writes and deletion, got %d writes, exists=%t", writes, exists)
			}
		})
	}
}

func TestSiteComposerCredentialPartialCreation(t *testing.T) {
	const base = testForgeSitePath + "/composer/credentials"
	const fields = testSiteFields + `"repository":"pkg.test","username":"user","password_wo_version":1`
	r := &siteComposerCredentialResource{client: serverMockClient(t,
		serverAPIStep{"POST " + base, `{"repository":"pkg.test","username":"user","password":"write-only"}`, 202, ""},
		serverAPIStep{"GET " + base + "/pkg.test", "", 403, ""},
	)}
	res := serverCreate(t, r, fields+"}", fields+`,"password_wo":"write-only"}`)
	var m siteComposerCredentialResourceModel
	checkServerDiags(t, res.State.Get(t.Context(), &m))
	if !res.Diagnostics.HasError() || m.Repository.ValueString() != "pkg.test" || !m.PasswordWO.IsNull() || !m.Password.IsNull() {
		t.Error("failed confirmation lost the repository identity or stored its secret")
	}
}
