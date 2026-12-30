package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func TestSiteNpmCredentialScopes(t *testing.T) {
	const base = testForgeSitePath + "/npm/credentials"
	const item = base + "/npm.test%2Fpackages"
	const registry = `"registry":"https://npm.test/packages/",`
	const initial = `{"data":{"id":"a","attributes":{"registry":"npm.test/packages","token":"***","scopes":["@awesome.me","@org"]}}}`
	const cleared = `{"data":{"id":"a","attributes":{"registry":"npm.test/packages","scopes":[]}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, `{"registry":"npm.test/packages","token":"mock-secret","scopes":["@awesome.me","@org"]}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"GET " + item, "", 200, initial},
		serverAPIStep{"PUT " + item, `{"registry":"npm.test/packages","token":"rotated-value","scopes":[]}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, cleared},
		serverAPIStep{"GET " + item, "", 200, cleared},
		serverAPIStep{"DELETE " + item, "", 202, ""},
		serverAPIStep{"GET " + item, "", 404, ""},
	)
	r := &siteNpmCredentialResource{client: c}
	created := serverCreate(t, r, testSiteFields+registry+`"scopes":["@awesome.me","@org"],"token":"mock-secret"}`)
	checkServerDiags(t, created.Diagnostics)
	var m siteNpmCredentialResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.Token.ValueString() != "mock-secret" || m.Registry.ValueString() != "https://npm.test/packages/" || len(m.Scopes.Elements()) != 2 {
		t.Fatal("configured registry, token or scopes were lost")
	}
	imported := serverImport(t, r, "test/11/22/https://npm.test/packages/")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.Token.IsNull() || len(m.Scopes.Elements()) != 2 || m.ID.ValueString() != "a" {
		t.Fatal("import included a masked token or lost scopes")
	}
	var data siteNpmCredentialDataSourceModel
	checkServerDiags(t, serverDataRead(t, &siteNpmCredentialDataSource{client: c}, testSiteFields+`"registry":"https://npm.test/packages/"}`).Get(t.Context(), &data))
	if !m.Scopes.Equal(data.Scopes) {
		t.Fatal("scopes differ between resource and data source")
	}
	const update = testSiteFields + registry + `"scopes":[],"token_wo_version":1`
	updated := serverUpdate(t, r, created.State, update+"}", update+`,"token_wo":"rotated-value"}`)
	checkServerDiags(t, updated.Diagnostics)
	checkServerDiags(t, updated.State.Get(t.Context(), &m))
	if strings.Contains(updated.State.Raw.String(), "rotated-value") || !m.Token.IsNull() || m.Scopes.IsNull() || len(m.Scopes.Elements()) != 0 {
		t.Fatal("write-only migration stored a token or did not clear scopes")
	}
	read := resource.ReadResponse{State: updated.State}
	r.Read(t.Context(), resource.ReadRequest{State: updated.State}, &read)
	checkServerDiags(t, read.Diagnostics)
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: updated.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestSiteNpmCredentialValidation(t *testing.T) {
	r := &siteNpmCredentialResource{client: serverMockClient(t)}
	for _, bad := range []string{
		`"token":null`,
		`"token":""`,
		`"token":"one","token_wo":"two","token_wo_version":1`,
		`"token_wo":"one"`,
		`"token_wo":"one","token_wo_version":0`,
		`"token":"one","scopes":["missing-prefix"]`,
		`"token":"one","scopes":[null]`,
	} {
		var out resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, testSiteFields+`"registry":"npm.test",`+bad+"}")}, &out)
		if !out.Diagnostics.HasError() {
			t.Error("invalid token or scope configuration accepted")
		}
	}
}

func TestSiteNpmCredentialKeepScopesOnRotation(t *testing.T) {
	const item = testForgeSitePath + "/npm/credentials/npm.test"
	const res = `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@org"]}}}`
	r := &siteNpmCredentialResource{client: serverMockClient(t,
		serverAPIStep{"GET " + item, "", 200, res},
		serverAPIStep{"GET " + item, "", 200, res},
		serverAPIStep{"PUT " + item, `{"registry":"npm.test","scopes":["@org"],"token":"rotated"}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, res},
	)}
	prev := serverImport(t, r, "test/11/22/npm.test")
	const plan = testSiteFields + `"registry":"https://npm.test/","token_wo_version":1`
	updated := serverUpdate(t, r, prev, plan+"}", plan+`,"token_wo":"rotated"}`)
	checkServerDiags(t, updated.Diagnostics)
	var state siteNpmCredentialResourceModel
	checkServerDiags(t, updated.State.Get(t.Context(), &state))
	if len(state.Scopes.Elements()) != 1 || !state.TokenWO.IsNull() || !state.Token.IsNull() {
		t.Error("token rotation changed package scopes or stored a secret")
	}
}

func TestSiteNpmCredentialPartialCreation(t *testing.T) {
	const base = testForgeSitePath + "/npm/credentials"
	const fields = testSiteFields + `"registry":"npm.test","token_wo_version":1`
	r := &siteNpmCredentialResource{client: serverMockClient(t,
		serverAPIStep{"POST " + base, `{"registry":"npm.test","token":"write-only"}`, 202, ""},
		serverAPIStep{"GET " + base + "/npm.test", "", 403, ""},
	)}
	res := serverCreate(t, r, fields+"}", fields+`,"token_wo":"write-only"}`)
	var m siteNpmCredentialResourceModel
	checkServerDiags(t, res.State.Get(t.Context(), &m))
	if !res.Diagnostics.HasError() || m.Registry.ValueString() != "npm.test" || !m.TokenWO.IsNull() || !m.Token.IsNull() {
		t.Error("failed confirmation lost the registry identity or stored its secret")
	}
}
