package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteNpmCredentialRotationPreservesNewScopes(t *testing.T) {
	const item = testForgeSitePath + "/npm/credentials/npm.test"
	const fields = testSiteFields + `"registry":"npm.test",`
	const fresh = `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@a","@b","@c"]}}}`
	r := &siteNpmCredentialResource{client: serverMockClient(t,
		serverAPIStep{"GET " + item, "", 200, fresh},
		serverAPIStep{"PUT " + item, `{"registry":"npm.test","token":"rotated","scopes":["@a","@b","@c"]}`, 202, ""},
		serverAPIStep{"GET " + item, "", 200, fresh},
	)}
	prior := tfsdk.State(serverPlan(t, r, fields+`"id":"a","scopes":["@a","@b"],"token_wo_version":1}`))
	plan := serverPlan(t, r, fields+`"token_wo_version":2}`)
	checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("scopes"), types.SetUnknown(types.StringType)))
	cfg := serverConfig(t, r, fields+`"token_wo":"rotated","token_wo_version":2}`)
	out := resource.UpdateResponse{State: prior}
	r.Update(t.Context(), resource.UpdateRequest{State: prior, Plan: plan, Config: cfg}, &out)
	checkServerDiags(t, out.Diagnostics)
	var got siteNpmCredentialResourceModel
	checkServerDiags(t, out.State.Get(t.Context(), &got))
	if len(got.Scopes.Elements()) != 3 || got.TokenWOVersion.ValueInt64() != 2 || !got.TokenWO.IsNull() || !got.Token.IsNull() {
		t.Fatal("rotation lost a scope added after planning or stored the write-only token")
	}
}

func TestSiteNpmCredentialPlannedScopes(t *testing.T) {
	const item = testForgeSitePath + "/npm/credentials/npm.test"
	const fields = testSiteFields + `"registry":"npm.test",`
	const initial = fields + `"id":"a","scopes":["@a","@b"],"token":"before"}`
	const reordered = `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@b","@a"]}}}`
	const saved = fields + `"token":"after","scopes":["@a","@b"]}`
	const shorter = fields + `"token":"after","scopes":["@a"]}`
	t.Run("ignore a shorter configuration", func(t *testing.T) {
		r := &siteNpmCredentialResource{client: serverMockClient(t,
			serverAPIStep{"GET " + item, "", 200, reordered},
			serverAPIStep{"PUT " + item, `{"registry":"npm.test","scopes":["@a","@b"],"token":"after"}`, 202, ""},
			serverAPIStep{"GET " + item, "", 200, reordered},
		)}
		prior := tfsdk.State(serverPlan(t, r, initial))
		out := serverUpdate(t, r, prior, saved, shorter)
		checkServerDiags(t, out.Diagnostics)
	})
	for _, tc := range []struct {
		name, reply string
	}{
		{"new scope", `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@a","@b","@c"]}}}`},
		{"different scope", `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@a","@c"]}}}`},
		{"missing scopes", `{"data":{"id":"a","attributes":{"registry":"npm.test"}}}`},
		{"null scopes", `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":null}}}`},
		{"missing registry", `{"data":{"id":"a","attributes":{"scopes":["@a","@b"]}}}`},
		{"other registry", `{"data":{"id":"a","attributes":{"registry":"other.test","scopes":["@a","@b"]}}}`},
		{"other credential", `{"data":{"id":"b","attributes":{"registry":"npm.test","scopes":["@a","@b"]}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &siteNpmCredentialResource{client: serverMockClient(t, serverAPIStep{"GET " + item, "", 200, tc.reply})}
			prior := tfsdk.State(serverPlan(t, r, initial))
			out := serverUpdate(t, r, prior, shorter)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("an unsafe update must stop before sending a token or changing state")
			}
		})
	}
}

func TestSiteNpmCredentialIgnoredRevision(t *testing.T) {
	const fields = testSiteFields + `"registry":"npm.test",`
	r := &siteNpmCredentialResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, fields+`"id":"a","scopes":["@a","@b"],"token_wo_version":1}`))
	for _, tc := range []struct {
		name, plan, config string
	}{
		{"ignored revision", fields + `"scopes":["@a"],"token_wo_version":1}`, fields + `"scopes":["@a"],"token_wo_version":2,"token_wo":"fixture"}`},
		{"conflicting revision", fields + `"scopes":["@a"],"token_wo_version":2}`, fields + `"scopes":["@a"],"token_wo_version":3,"token_wo":"fixture"}`},
		{"other registry", fields + `"scopes":["@a"],"token_wo_version":2}`, testSiteFields + `"registry":"other.test","scopes":["@a"],"token_wo_version":2,"token_wo":"fixture"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := serverUpdate(t, r, prior, tc.plan, tc.config)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) || strings.Contains(out.Diagnostics.Errors()[0].Detail(), "fixture") {
				t.Fatal("a scope edit must not send a token for another revision or registry")
			}
		})
	}
}

func TestSiteNpmCredentialScopeChangeNeedsPlannedRotation(t *testing.T) {
	const fields = testSiteFields + `"registry":"npm.test",`
	const get = "GET " + testForgeSitePath + "/npm/credentials/npm.test"
	const plan = fields + `"scopes":["@a"],"token_wo_version":1}`
	const cfg = fields + `"scopes":["@a"],"token_wo_version":1,"token_wo":"fixture"}`
	for _, tc := range []struct {
		name, scopes string
		wantError    bool
	}{
		{"new revision required", `["@a","@b"]`, true},
		{"target already reached", `["@a"]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":` + tc.scopes + `}}}`
			r := &siteNpmCredentialResource{client: serverMockClient(t, serverAPIStep{get, "", 200, reply})}
			prior := tfsdk.State(serverPlan(t, r, fields+`"id":"a","scopes":["@a","@b"],"token_wo_version":1}`))
			out := serverUpdate(t, r, prior, plan, cfg)
			if out.Diagnostics.HasError() != tc.wantError {
				t.Fatalf("unexpected diagnostics: %v", out.Diagnostics)
			}
			if tc.wantError {
				if !strings.Contains(out.Diagnostics.Errors()[0].Detail(), "token_wo_version") || !out.State.Raw.Equal(prior.Raw) {
					t.Fatal("an unapproved rotation must keep the original state and explain the required revision")
				}
				return
			}
			var got siteNpmCredentialResourceModel
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			if got.ID.ValueString() != "a" || len(got.Scopes.Elements()) != 1 || !got.TokenWO.IsNull() {
				t.Fatal("failed to record the already effective scopes without writing the token")
			}
		})
	}
}

func TestSiteNpmCredentialRotationAtScopeTarget(t *testing.T) {
	const item = testForgeSitePath + "/npm/credentials/npm.test"
	const fields = testSiteFields + `"registry":"npm.test",`
	const before = fields + `"id":"a","scopes":["@a","@b"],`
	const after = fields + `"scopes":["@a"],`
	const target = `{"data":{"id":"a","attributes":{"registry":"npm.test","scopes":["@a"]}}}`
	const legacy = after + `"token":"rotated"}`
	const revision = after + `"token_wo_version":2}`
	const config = after + `"token_wo_version":2,"token_wo":"rotated"}`
	const initial = before + `"token_wo_version":1}`
	for _, tc := range []struct {
		name, prior, plan, config, confirmation string
		wantError                               bool
	}{
		{"legacy token", before + `"token":"original"}`, legacy, legacy, target, false},
		{"new revision", initial, revision, config, target, false},
		{"missing scopes", initial, revision, config, `{"data":{"id":"a","attributes":{"registry":"npm.test"}}}`, true},
		{"different credential", initial, revision, config, strings.Replace(target, `"id":"a"`, `"id":"b"`, 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &siteNpmCredentialResource{client: serverMockClient(t,
				serverAPIStep{"GET " + item, "", 200, target},
				serverAPIStep{"PUT " + item, `{"registry":"npm.test","token":"rotated","scopes":["@a"]}`, 202, ""},
				serverAPIStep{"GET " + item, "", 200, tc.confirmation},
			)}
			prior := tfsdk.State(serverPlan(t, r, tc.prior))
			out := serverUpdate(t, r, prior, tc.plan, tc.config)
			if tc.wantError {
				if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
					t.Fatal("an unconfirmed rotation must not advance the revision")
				}
				return
			}
			checkServerDiags(t, out.Diagnostics)
			var got, expected siteNpmCredentialResourceModel
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			checkServerDiags(t, serverPlan(t, r, tc.plan).Get(t.Context(), &expected))
			if !got.Token.Equal(expected.Token) || !got.TokenWOVersion.Equal(expected.TokenWOVersion) ||
				!got.TokenWO.IsNull() || !got.Scopes.Equal(expected.Scopes) || got.ID.ValueString() != "a" {
				t.Fatal("rotation did not record the planned credentials and scopes")
			}
		})
	}
}

func TestSiteNpmCredentialRevisionDiagnostics(t *testing.T) {
	const fields = testSiteFields + `"registry":"npm.test",`
	const initial = fields + `"scopes":["@a","@b"],"token_wo_version":1}`
	const shorter = fields + `"scopes":["@a"],"token_wo_version":1}`
	const rotate = fields + `"scopes":["@a"],"token_wo_version":2}`
	r := NewSiteNpmCredentialResource()
	modifier, ok := r.(resource.ResourceWithModifyPlan)
	if !ok {
		t.Fatal("scope edits must explain when a new token revision is required")
	}
	for _, tc := range []struct {
		name, prior, next string
		unknown, warn     bool
	}{
		{"known same revision", initial, shorter, false, true},
		{"revision not resolved yet", initial, shorter, true, true},
		{"new revision", initial, rotate, false, false},
		{"same scopes", initial, initial, false, false},
		{"rotation only", initial, initial, true, false},
		{"unmanaged scopes", initial, fields + `"token_wo_version":1}`, false, false},
		{"different registry", initial, strings.Replace(shorter, "npm.test", "other.test", 1), false, false},
		{"different site", initial, strings.Replace(shorter, `"site_id":22`, `"site_id":33`, 1), false, false},
		{"after import", fields + `"scopes":["@a","@b"]}`, shorter, false, false},
		{"legacy token", fields + `"token":"original","scopes":["@a","@b"]}`, fields + `"token":"original","scopes":["@a"]}`, false, false},
		{"create", "null", shorter, false, false},
		{"destroy", initial, "null", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := serverPlan(t, r, tc.next)
			if tc.unknown {
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("token_wo_version"), types.Int64Unknown()))
			}
			req := resource.ModifyPlanRequest{State: tfsdk.State(serverPlan(t, r, tc.prior)), Plan: plan}
			out := resource.ModifyPlanResponse{Plan: plan}
			modifier.ModifyPlan(t.Context(), req, &out)
			if out.Diagnostics.HasError() || len(out.RequiresReplace) != 0 || !out.Plan.Raw.Equal(plan.Raw) {
				t.Fatal("an advisory must allow replacement and leave the plan unchanged")
			}
			warnings := out.Diagnostics.Warnings()
			if !tc.warn && len(warnings) != 0 {
				t.Fatalf("unexpected scope warning: %v", warnings)
			}
			if tc.warn && (len(warnings) != 1 || !strings.Contains(warnings[0].Detail(), "token_wo_version")) {
				t.Fatalf("missing revision guidance: %v", warnings)
			}
		})
	}
}

func TestSiteNpmCredentialRequiresKnownTokenPair(t *testing.T) {
	const fields = testSiteFields + `"registry":"npm.test","scopes":["@a"],`
	const planned = fields + `"token_wo_version":2}`
	const config = fields + `"token_wo":"fixture","token_wo_version":2}`
	r := &siteNpmCredentialResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, fields+`"id":"a","token_wo_version":1}`))
	for _, tc := range []struct{ name, raw, target string }{
		{"missing token", planned, planned},
		{"empty token", strings.Replace(config, "fixture", "", 1), planned},
		{"missing revision", fields + `"token_wo":"fixture"}`, planned},
		{"nonpositive revision", strings.Replace(config, ":2}", ":0}", 1), strings.Replace(planned, ":2}", ":0}", 1)},
		{"unknown input revision", config, planned},
		{"unknown plan revision", config, planned},
		{"unknown token", config, planned},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := serverPlan(t, r, tc.target)
			input := serverPlan(t, r, tc.raw)
			switch tc.name {
			case "unknown input revision":
				checkServerDiags(t, input.SetAttribute(t.Context(), path.Root("token_wo_version"), types.Int64Unknown()))
			case "unknown plan revision":
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("token_wo_version"), types.Int64Unknown()))
			case "unknown token":
				checkServerDiags(t, input.SetAttribute(t.Context(), path.Root("token_wo"), types.StringUnknown()))
			}
			out := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), resource.UpdateRequest{State: prior, Plan: plan, Config: tfsdk.Config(input)}, &out)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("an invalid token pair must fail before any request")
			}
			for _, d := range out.Diagnostics {
				if strings.Contains(d.Summary()+d.Detail(), "fixture") {
					t.Fatal("diagnostics exposed a write-only value")
				}
			}
		})
	}
}
