package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSecurityRulePlanCredentials(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/4/security-rules/62"
	const base = `{"organization":"test","server_id":3,"site_id":4,"id":62,"path":"/admin","name":"updated","credentials":`
	const a = `{"username":"a"}`
	const b = `{"username":"b"}`
	const both = `[` + a + `,` + b + `]`
	const one = `[` + a + `]`
	const a1 = `{"username":"a","password_version":1}`
	const b3 = `{"username":"b","password_version":3}`
	const swapped = `[{"username":"b","password_version":3,"password":"unused-b"},{"username":"a","password_version":1,"password":"unused-a"}]`
	const rev = `[` + a1 + `,{"username":"b","password_version":1}]`
	const next = `[{"username":"a","password_version":2},{"username":"b","password_version":2}]`
	const rotated = `[{"username":"b","password_version":2,"password":"fixture-b"},{"username":"a","password_version":2,"password":"fixture-a"}]`
	for _, tc := range []struct{ name, prior, plan, config, sent string }{
		{"ignored removal", both, both, one, both},
		{"ignored omission", both, both, "null", both},
		{"explicit removal", both, one, one, one},
		{"adopt imported names", "null", both, both, both},
		{"ignored rotation", rev, rev, rotated, both},
		{"ignored first revision", both, both, `[{"username":"a","password_version":1,"password":"unused"},` + b + `]`, both},
		{"ignored username", both, both, `[{"username":"other","password":"unused"},` + b + `]`, both},
		{"one rotation", rev, `[{"username":"a","password_version":2},{"username":"b","password_version":1}]`, rotated, `[{"username":"a","password":"fixture-a"},` + b + `]`},
		{"ignored entry", rev, rev, `[{"username":"a","password_version":1,"password":"unused"}]`, both},
		{"different revisions reordered", `[` + a1 + `,` + b3 + `]`, `[` + b3 + `,` + a1 + `]`, swapped, `[` + b + `,` + a + `]`},
		{"reorder", both, `[` + b + `,` + a + `]`, both, `[` + b + `,` + a + `]`},
		{"rotation by name", rev, next, rotated, `[{"username":"a","password":"fixture-a"},{"username":"b","password":"fixture-b"}]`},
		{"new username", one, both, `[{"username":"b","password":"fixture-b"},` + a + `]`, `[` + a + `,{"username":"b","password":"fixture-b"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &securityRuleResource{client: serverMockClient(t,
				serverAPIStep{"PUT " + endpoint, `{"name":"updated","path":"/admin","credentials":` + tc.sent + `}`, 202, ""},
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"62","attributes":{"name":"updated","path":"/admin","status":"installed"}}}`},
			)}
			prior := tfsdk.State(serverPlan(t, r, strings.Replace(base, "updated", "private", 1)+tc.prior+"}"))
			plan := base + tc.plan + "}"
			out := serverUpdate(t, r, prior, plan, base+tc.config+"}")
			checkServerDiags(t, out.Diagnostics)
			var want, got securityRuleResourceModel
			checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &want))
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			if !want.Credentials.Equal(got.Credentials) {
				t.Fatal("state must retain the planned usernames and revisions without passwords")
			}
		})
	}
}

func TestSecurityRulePlanUnsafeCredentials(t *testing.T) {
	const base = `{"organization":"test","server_id":3,"site_id":4,"id":62,"name":"private","credentials":`
	const old = `[{"username":"a","password_version":1}]`
	const next = `[{"username":"a","password_version":2}]`
	const supplied = `[{"username":"a","password_version":2,"password":"fixture"}]`
	for _, tc := range []struct{ name, prior, plan, config string }{
		{"import without planned names", "null", "null", supplied},
		{"missing password", old, next, next},
		{"wrong identity", old, next, `[{"username":"b","password_version":2,"password":"fixture"}]`},
		{"rename with ignored revision", old, `[{"username":"c","password_version":1}]`, `[{"username":"c","password_version":2,"password":"fixture"}]`},
		{"wrong revision", old, next, `[{"username":"a","password_version":3,"password":"fixture"}]`},
		{"new username without a password", old, `[{"username":"b"}]`, `[{"username":"a"}]`},
		{"ambiguous identity", old, next, `[{"username":"a","password":"fixture"},{"username":"a","password_version":2,"password":"fixture"}]`},
		{"duplicate planned username", old, `[{"username":"a"},{"username":"a"}]`, supplied},
		{"unknown list", old, next, supplied},
		{"unknown username", old, next, supplied},
		{"unknown revision", old, next, supplied},
		{"unknown password", old, next, supplied},
		{"unknown path", old, next, supplied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &securityRuleResource{client: serverMockClient(t)}
			prior := tfsdk.State(serverPlan(t, r, base+tc.prior+"}"))
			plan := serverPlan(t, r, base+tc.plan+"}")
			config := serverPlan(t, r, base+tc.config+"}")
			entry := path.Root("credentials").AtListIndex(0)
			switch tc.name {
			case "unknown list":
				var credentials types.List
				checkServerDiags(t, plan.GetAttribute(t.Context(), path.Root("credentials"), &credentials))
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("credentials"), types.ListUnknown(credentials.ElementType(t.Context()))))
			case "unknown username":
				checkServerDiags(t, plan.SetAttribute(t.Context(), entry.AtName("username"), types.StringUnknown()))
			case "unknown revision":
				checkServerDiags(t, plan.SetAttribute(t.Context(), entry.AtName("password_version"), types.Int64Unknown()))
			case "unknown password":
				checkServerDiags(t, config.SetAttribute(t.Context(), entry.AtName("password"), types.StringUnknown()))
			case "unknown path":
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("path"), types.StringUnknown()))
			}
			req := resource.UpdateRequest{State: prior, Plan: plan, Config: tfsdk.Config(config)}
			out := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, &out)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("ambiguous credentials must fail before writing and keep the prior state")
			}
			for _, err := range out.Diagnostics.Errors() {
				if _, hasPath := err.(diag.DiagnosticWithPath); hasPath || strings.Contains(err.Summary()+err.Detail(), "fixture") {
					t.Fatal("diagnostics must not display the credential expression or its passwords")
				}
			}
		})
	}
}

func TestSecurityRulePlanIgnoredPassword(t *testing.T) {
	const base = `{"organization":"test","server_id":3,"site_id":4,"id":62,"credentials":[{"username":"a","password_version":`
	const old = base + `1}],"name":"private"}`
	r := &securityRuleResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, old))
	for _, revision := range []string{"1", "2"} {
		// The filtered configuration contains no write-only password. An
		// unchanged entry is still usable for a name-only update.
		value := base + revision + `}],"name":"updated"}`
		req := resource.ModifyPlanRequest{State: prior, Plan: serverPlan(t, r, value), Config: serverConfig(t, r, value)}
		var out resource.ModifyPlanResponse
		r.ModifyPlan(t.Context(), req, &out)
		if out.Diagnostics.HasError() != (revision == "2") {
			t.Fatal("only a planned rotation needs a write-only password")
		}
	}
}
