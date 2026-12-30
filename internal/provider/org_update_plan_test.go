package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

func TestTeamUpdateUsesPlannedMemberships(t *testing.T) {
	const item = "/api/orgs/test/teams/9"
	const get = "GET " + item
	const old = `{"data":{"type":"teams","id":"9","attributes":{"name":"Ops"}}}`
	const renamed = `{"data":{"type":"teams","id":"9","attributes":{"name":"Support"}}}`
	const members = `{"data":[{"id":"12","relationships":{"role":{"data":{"id":"3"}}}},{"id":"7","relationships":{"role":{"data":{"id":"8"}}}}]}`
	const users = `"users":[{"id":7,"role_id":8},{"id":12}]}`
	const fields = `{"organization":"test","id":9,`
	const plan = fields + `"name":"Support",` + users
	const config = fields + `"name":"Support","users":[{"id":7,"role_id":5}]}`
	r := &teamResource{client: serverMockClient(t,
		serverAPIStep{get, "", 200, old},
		serverAPIStep{get + "/members", "", 200, members},
		serverAPIStep{"PUT " + item, `{"name":"Support","users":[{"id":7,"role":{"id":8}},{"id":12,"role":{"id":3}}]}`, 200, renamed},
		serverAPIStep{get, "", 200, renamed},
		serverAPIStep{get + "/members", "", 200, members},
	)}
	prior := tfsdk.State(serverPlan(t, r, fields+`"name":"Ops",`+users))
	out := serverUpdate(t, r, prior, plan, config)
	checkServerDiags(t, out.Diagnostics)
	var got, expected teamResourceModel
	checkServerDiags(t, out.State.Get(t.Context(), &got))
	checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &expected))
	if !got.Users.Equal(expected.Users) || !got.Name.Equal(expected.Name) {
		t.Fatal("rename lost a planned member or took ownership of a default role")
	}
}

func TestOrgRoleUpdateUsesPlannedPermissions(t *testing.T) {
	const item = "/api/orgs/test/roles/8"
	const get = "GET " + item
	const old = `{"data":{"type":"customRoles","id":"8","attributes":{"name":"Ops"}}}`
	const renamed = `{"data":{"type":"customRoles","id":"8","attributes":{"name":"Support"}}}`
	const permissions = `{"data":[{"id":"12","attributes":{"name":"site:manage-deploys"}},{"id":"7","attributes":{"name":"server:view"}}]}`
	const fields = `{"organization":"test","id":"8",`
	const retained = `"description":"Staff","permissions":["server:view","site:manage-deploys"]}`
	const plan = fields + `"name":"Support",` + retained
	const config = fields + `"name":"Support","description":"Ignored","permissions":["server:view"]}`
	r := &orgRoleResource{client: serverMockClient(t,
		serverAPIStep{get, "", 200, old},
		serverAPIStep{get + "/permissions", "", 200, permissions},
		serverAPIStep{"PUT " + item, `{"name":"Support","description":"Staff","permissions":["server:view","site:manage-deploys"]}`, 200, renamed},
		serverAPIStep{get, "", 200, renamed},
		serverAPIStep{get + "/permissions", "", 200, permissions},
	)}
	prior := tfsdk.State(serverPlan(t, r, fields+`"name":"Ops",`+retained))
	out := serverUpdate(t, r, prior, plan, config)
	checkServerDiags(t, out.Diagnostics)
	var got, expected orgRoleResourceModel
	checkServerDiags(t, out.State.Get(t.Context(), &got))
	checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &expected))
	if !got.Permissions.Equal(expected.Permissions) || !got.Description.Equal(expected.Description) || !got.Name.Equal(expected.Name) {
		t.Fatal("role update used ignored settings instead of the plan")
	}
}

func TestTeamUpdateChecksTheFreshTarget(t *testing.T) {
	const get = "GET /api/orgs/test/teams/9"
	const initial = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8},{"id":12,"role_id":8}]}`
	const plan = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8}]}`
	const target = `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"8"}}}}]}`
	for _, tc := range []struct {
		name, team, members string
		wantError           bool
	}{
		{"already reached", "Ops", target, false},
		{"renamed elsewhere", "External", target, true},
		{"role changed", "Ops", `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"5"}}}}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &teamResource{client: serverMockClient(t,
				serverAPIStep{get, "", 200, `{"data":{"id":"9","attributes":{"name":"` + tc.team + `"}}}`},
				serverAPIStep{get + "/members", "", 200, tc.members},
			)}
			prior := tfsdk.State(serverPlan(t, r, initial))
			out := serverUpdate(t, r, prior, plan)
			if out.Diagnostics.HasError() != tc.wantError || tc.wantError && !out.State.Raw.Equal(prior.Raw) {
				t.Fatalf("unexpected outcome for a saved membership change: %v", out.Diagnostics)
			}
			if !tc.wantError && !out.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
				t.Fatal("the already effective membership was not recorded")
			}
		})
	}
}

func TestOrgRoleUpdateChecksTheFreshTarget(t *testing.T) {
	const get = "GET /api/orgs/test/roles/8"
	const initial = `{"organization":"test","id":"8","name":"Ops","permissions":["server:view","site:manage-deploys"]}`
	const plan = `{"organization":"test","id":"8","name":"Ops","permissions":["server:view"]}`
	for _, tc := range []struct {
		name, role, permission string
		wantError              bool
	}{
		{"already reached", "Ops", "server:view", false},
		{"renamed elsewhere", "External", "server:view", true},
		{"other permission", "Ops", "team:view", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &orgRoleResource{client: serverMockClient(t,
				serverAPIStep{get, "", 200, `{"data":{"id":"8","attributes":{"name":"` + tc.role + `"}}}`},
				serverAPIStep{get + "/permissions", "", 200, `{"data":[{"id":"1","attributes":{"name":"` + tc.permission + `"}}]}`},
			)}
			prior := tfsdk.State(serverPlan(t, r, initial))
			out := serverUpdate(t, r, prior, plan)
			if out.Diagnostics.HasError() != tc.wantError || tc.wantError && !out.State.Raw.Equal(prior.Raw) {
				t.Fatalf("unexpected outcome for a saved permission change: %v", out.Diagnostics)
			}
			if !tc.wantError && !out.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
				t.Fatal("the already effective permissions were not recorded")
			}
		})
	}
}

func TestTeamUpdateConfirmsRequestedRemoval(t *testing.T) {
	const item = "/api/orgs/test/teams/9"
	const initial = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8},{"id":12,"role_id":8}]}`
	const plan = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8}]}`
	team := serverAPIStep{"GET " + item, "", 200, `{"data":{"id":"9","attributes":{"name":"Ops"}}}`}
	both := serverAPIStep{"GET " + item + "/members", "", 200, `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"8"}}}},{"id":"12","relationships":{"role":{"data":{"id":"8"}}}}]}`}
	r := &teamResource{client: serverMockClient(t,
		team, both,
		serverAPIStep{"PUT " + item, `{"name":"Ops","users":[{"id":7,"role":{"id":8}}]}`, 200, ""},
		team, both,
	)}
	prior := tfsdk.State(serverPlan(t, r, initial))
	out := serverUpdate(t, r, prior, plan)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
		t.Fatal("a merge that left the second member in place cannot confirm a removal")
	}
}

func TestTeamUpdateAcceptsEffectiveRoleAtTarget(t *testing.T) {
	const get = "GET /api/orgs/test/teams/9"
	const initial = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8},{"id":12,"role_id":8}]}`
	const plan = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7}]}`
	r := &teamResource{client: serverMockClient(t,
		serverAPIStep{get, "", 200, `{"data":{"id":"9","attributes":{"name":"Ops"}}}`},
		serverAPIStep{get + "/members", "", 200, `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"8"}}}}]}`},
	)}
	prior := tfsdk.State(serverPlan(t, r, initial))
	out := serverUpdate(t, r, prior, plan)
	checkServerDiags(t, out.Diagnostics)
	if !out.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
		t.Fatal("an already effective default role must stay delegated")
	}
}
