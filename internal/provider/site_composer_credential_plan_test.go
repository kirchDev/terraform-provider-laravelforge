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

func TestSiteComposerCredentialPlanWarning(t *testing.T) {
	r := &siteComposerCredentialResource{client: serverMockClient(t)}
	modifier, ok := any(r).(resource.ResourceWithModifyPlan)
	if !ok {
		t.Fatal("username changes without a new revision need a conditional plan warning")
	}
	prior := siteComposerCredentialResourceModel{
		Organization: types.StringValue("test"), ServerID: types.Int64Value(11), SiteID: types.Int64Value(22),
		Repository: types.StringValue("pkg.invalid"), Username: types.StringValue("reader"), PasswordWOVersion: types.Int64Value(1),
	}
	change := prior
	change.Username = types.StringValue("writer")
	for _, tc := range []struct {
		name    string
		version types.Int64
		warn    bool
	}{
		{"same", types.Int64Value(1), true},
		{"unknown", types.Int64Unknown(), true},
		{"ignored first revision", types.Int64Null(), true},
		{"ignored legacy password", types.Int64Null(), false},
		{"rotation", types.Int64Value(2), false},
		{"no change", types.Int64Value(1), false},
		{"replacement", types.Int64Value(1), false},
		{"create", types.Int64Value(1), false},
		{"destroy", types.Int64Value(1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := change
			m.PasswordWOVersion = tc.version
			if tc.name == "no change" {
				m.Username = prior.Username
			}
			if tc.name == "replacement" {
				m.Repository = types.StringValue("other.invalid")
			}
			before, config := prior, m
			if tc.version.IsNull() {
				before.PasswordWOVersion = types.Int64Null()
				if tc.name == "ignored first revision" {
					config.PasswordWOVersion = types.Int64Value(1)
				} else {
					config.Password = types.StringValue("ignored")
				}
			}
			req := resource.ModifyPlanRequest{
				State: tfsdk.State(orgPlan(t, r, &before)), Plan: orgPlan(t, r, &m), Config: tfsdk.Config(orgPlan(t, r, &config)),
			}
			if tc.name == "create" {
				req.State = tfsdk.State(serverPlan(t, r, "null"))
			}
			if tc.name == "destroy" {
				req.Plan = serverPlan(t, r, "null")
			}
			var resp resource.ModifyPlanResponse
			modifier.ModifyPlan(t.Context(), req, &resp)
			checkServerDiags(t, resp.Diagnostics)
			warnings := resp.Diagnostics.Warnings()
			if (len(warnings) != 0) != tc.warn {
				t.Fatal("unexpected Composer revision warning")
			}
			if tc.warn {
				warning, ok := warnings[0].(diag.DiagnosticWithPath)
				if !ok || !warning.Path().Equal(path.Root("password_wo_version")) || !strings.Contains(warning.Detail(), "password_wo_version") {
					t.Fatal("expected an actionable warning on the write-only revision")
				}
			}
		})
	}
}

func TestSiteComposerCredentialPlanRevisionGuard(t *testing.T) {
	const base = testSiteFields + `"repository":"pkg.invalid",`
	const original = base + `"id":"opaque","username":"reader","password_wo_version":1}`
	const change = base + `"username":"writer",`
	const item = testForgeSitePath + "/composer/credentials/pkg.invalid"
	const old = `{"data":{"id":"opaque","attributes":{"repository":"pkg.invalid","username":"reader","password":"***"}}}`
	for _, tc := range []struct {
		name, planned, configured string
		checkUsername             bool
	}{
		{"unchanged", `"password_wo_version":1`, `"password_wo_version":1,"password_wo":"do-not-submit"`, true},
		{"ignored", `"password_wo_version":1`, `"password_wo_version":2,"password_wo":"do-not-submit"`, true},
		{"mismatch", `"password_wo_version":2`, `"password_wo_version":3,"password_wo":"do-not-submit"`, false},
		{"missing revision", `"password_wo_version":null`, `"password_wo_version":1,"password_wo":"do-not-submit"`, false},
		{"missing password", `"password_wo_version":2`, `"password_wo_version":2`, false},
		{"empty", `"password_wo_version":2`, `"password_wo_version":2,"password_wo":""`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []serverAPIStep
			if tc.checkUsername {
				steps = append(steps, serverAPIStep{"GET " + item, "", 200, old})
			}
			r := &siteComposerCredentialResource{client: serverMockClient(t, steps...)}
			prior := tfsdk.State(serverPlan(t, r, original))
			out := serverUpdate(t, r, prior, change+tc.planned+"}", change+tc.configured+"}")
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("a blocked username update must preserve the previous credential")
			}
			d := out.Diagnostics.Errors()[0]
			field := "password_wo_version"
			if tc.name == "missing password" || tc.name == "empty" {
				field = "password_wo"
			}
			if strings.Contains(d.Summary()+d.Detail(), "do-not-submit") || !strings.Contains(d.Detail(), field) {
				t.Fatal("expected a safe, actionable credential diagnostic")
			}
		})
	}
}

func TestSiteComposerCredentialPlanRequiredPassword(t *testing.T) {
	const item = testForgeSitePath + "/composer/credentials/pkg.invalid"
	const base = testSiteFields + `"repository":"pkg.invalid",`
	const original = base + `"username":"reader","id":"opaque",`
	const change = base + `"username":"writer",`
	const response = `{"data":{"id":"opaque","attributes":{"repository":"pkg.invalid","username":"writer","password":"***"}}}`
	for _, tc := range []struct {
		name, prior, planned, configured, sent string
	}{
		{"already reached", `"password_wo_version":1`, `"password_wo_version":1`, `"password_wo_version":1,"password_wo":"do-not-submit"`, ""},
		{"already reached with ignored revision", `"password_wo_version":1`, `"password_wo_version":1`, `"password_wo_version":2,"password_wo":"do-not-submit"`, ""},
		{"rotation", `"password_wo_version":1`, `"password_wo_version":2`, `"password_wo_version":2,"password_wo":"next"`, "next"},
		{"ignored stored password", `"password":"stored"`, `"password":"stored"`, `"password":"ignored"`, "stored"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var steps []serverAPIStep
			if tc.sent != "" {
				steps = append(steps, serverAPIStep{"PUT " + item, `{"repository":"pkg.invalid","username":"writer","password":"` + tc.sent + `"}`, 202, ""})
			}
			steps = append(steps, serverAPIStep{"GET " + item, "", 200, response})
			r := &siteComposerCredentialResource{client: serverMockClient(t, steps...)}
			prior := tfsdk.State(serverPlan(t, r, original+tc.prior+"}"))
			out := serverUpdate(t, r, prior, change+tc.planned+"}", change+tc.configured+"}")
			checkServerDiags(t, out.Diagnostics)
			want := serverPlan(t, r, change+`"id":"opaque",`+tc.planned+"}")
			if !out.State.Raw.Equal(want.Raw) {
				t.Fatal("unexpected Composer credential state")
			}
			again := serverUpdate(t, r, out.State, change+tc.planned+"}", change+tc.configured+"}")
			checkServerDiags(t, again.Diagnostics)
			if !again.State.Raw.Equal(want.Raw) {
				t.Fatal("a computed ID must not trigger another PUT")
			}
		})
	}
}

func TestSiteComposerCredentialPlanUnresolvedInput(t *testing.T) {
	r := &siteComposerCredentialResource{client: serverMockClient(t)}
	m := siteComposerCredentialResourceModel{
		Organization: types.StringValue("test"), ServerID: types.Int64Value(11), SiteID: types.Int64Value(22),
		Repository: types.StringValue("pkg.invalid"), Username: types.StringValue("reader"), PasswordWOVersion: types.Int64Value(1),
	}
	state := tfsdk.State(orgPlan(t, r, &m))
	m.PasswordWOVersion = types.Int64Value(2)
	for _, field := range []string{"config revision", "plan revision", "password", "username", "target"} {
		plan, cfg := m, m
		cfg.PasswordWO = types.StringValue("do-not-submit")
		switch field {
		case "config revision":
			cfg.PasswordWOVersion = types.Int64Unknown()
		case "plan revision":
			plan.PasswordWOVersion = types.Int64Unknown()
		case "password":
			cfg.PasswordWO = types.StringUnknown()
		case "username":
			plan.Username = types.StringUnknown()
		case "target":
			cfg.SiteID = types.Int64Value(44)
		}
		resp := resource.UpdateResponse{State: state}
		r.Update(t.Context(), resource.UpdateRequest{
			State: state, Plan: orgPlan(t, r, &plan), Config: tfsdk.Config(orgPlan(t, r, &cfg)),
		}, &resp)
		if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
			t.Errorf("%s must block the write and preserve state", field)
		}
	}
}
