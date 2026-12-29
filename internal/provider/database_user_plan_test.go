package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestDatabaseUserPlanGrants(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/users/8"
	const base = `{"organization":"test","server_id":3,"id":8,"name":"app"`
	const both = `,"database_ids":[4,5]`
	const one = `,"database_ids":[4]`
	const rev = `,"password_wo_version":1`
	read := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"8","attributes":{"name":"app","status":"installed"}}}`}
	for _, tc := range []struct{ name, prior, plan, config, body string }{
		{"local read-only adoption", both, both + `,"read_only":true`, one + `,"read_only":true`, ""},
		{"ignored empty grants", both, both, `,"database_ids":[]`, ""},
		{"ignored grants during rotation", both, both + rev, one + rev + `,"password_wo":"fixture"`, `{"database_ids":[4,5],"password":"fixture"}`},
		{"legacy rotation", both, both + `,"password":"new"`, one + `,"password":"new"`, `{"database_ids":[4,5],"password":"new"}`},
		{"ignored read-only", both + `,"read_only":true`, one + `,"read_only":true`, one + `,"read_only":false`, `{"database_ids":[4]}`},
		{"grant removal", both, one, one, `{"database_ids":[4]}`},
		{"request revocation", both, `,"database_ids":[]`, `,"database_ids":[]`, `{"database_ids":[]}`},
		{"stop managing", both, "", "", ""},
		{"no grants after import", "", `,"read_only":true`, one + `,"read_only":true`, ""},
		{"ignored revision", both + rev, one + rev, one + `,"password_wo_version":2,"password_wo":"unused"`, `{"database_ids":[4]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []serverAPIStep{read}
			if tc.body != "" {
				steps = append([]serverAPIStep{{"PUT " + endpoint, tc.body, 202, ""}}, steps...)
			}
			r := &databaseUserResource{client: serverMockClient(t, steps...)}
			prior := tfsdk.State(serverPlan(t, r, base+tc.prior+"}"))
			plan := base + tc.plan + "}"
			out := serverUpdate(t, r, prior, plan, base+tc.config+"}")
			checkServerDiags(t, out.Diagnostics)
			var want, got databaseUserResourceModel
			checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &want))
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			if !want.DatabaseIDs.Equal(got.DatabaseIDs) || !want.ReadOnly.Equal(got.ReadOnly) || !got.PasswordWO.IsNull() {
				t.Fatal("unreadable fields did not match the plan")
			}
		})
	}
}

func TestDatabaseUserPlanUnsafeRotation(t *testing.T) {
	const base = `{"organization":"test","server_id":3,"id":8,"name":"app"`
	const rev = `,"password_wo_version":2`
	const ids = `,"database_ids":[4,5]`
	const password = `,"password_wo":"fixture"`
	for _, tc := range []struct{ name, planned, config string }{
		{"no planned grants", rev, rev + password + ids},
		{"unconfirmed grants", rev + ids, rev + password},
		{"unknown grants", rev + ids, rev + password + ids},
		{"unknown revision", rev + ids, rev + password + ids},
		{"unknown password", rev + ids, rev + password + ids},
		{"wrong revision", rev + ids, `,"password_wo_version":3` + password + ids},
		{"missing password", rev + ids, rev + ids},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &databaseUserResource{client: serverMockClient(t)}
			prior := tfsdk.State(serverPlan(t, r, base+ids+"}"))
			plan := serverPlan(t, r, base+tc.planned+"}")
			config := serverPlan(t, r, base+tc.config+"}")
			switch tc.name {
			case "unknown grants":
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("database_ids"), types.SetUnknown(types.Int64Type)))
			case "unknown revision":
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("password_wo_version"), types.Int64Unknown()))
			case "unknown password":
				checkServerDiags(t, config.SetAttribute(t.Context(), path.Root("password_wo"), types.StringUnknown()))
			}
			req := resource.UpdateRequest{State: prior, Plan: plan, Config: tfsdk.Config(config)}
			out := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), req, &out)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) || strings.Contains(out.Diagnostics.Errors()[0].Detail(), "fixture") {
				t.Fatal("unsafe rotation must stop before writing and keep the prior state")
			}
		})
	}
}

func TestDatabaseUserPlanIgnoredPasswordFields(t *testing.T) {
	const base = `{"organization":"test","server_id":3,"id":8,"name":"app"`
	const one = base + `,"database_ids":[4]`
	r := &databaseUserResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, base+`,"database_ids":[4,5]}`))
	// During planning Core filters ignored fields in Config as well as Plan.
	for _, tc := range []struct {
		name, planned, filtered string
		fail                    bool
	}{
		{"ignored first revision", "", `,"password_wo":"fixture"`, false},
		{"ignored input", `,"password_wo_version":1`, `,"password_wo_version":1`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := resource.ModifyPlanRequest{State: prior, Plan: serverPlan(t, r, one+tc.planned+"}"), Config: serverConfig(t, r, one+tc.filtered+"}")}
			var out resource.ModifyPlanResponse
			r.ModifyPlan(t.Context(), req, &out)
			if out.Diagnostics.HasError() != tc.fail {
				t.Fatal("only a planned rotation needs a write-only password")
			}
		})
	}
}
