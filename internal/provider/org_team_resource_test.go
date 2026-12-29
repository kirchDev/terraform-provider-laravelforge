package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgTeamAssignments(t *testing.T) {
	const (
		base    = "/api/orgs/test/teams"
		item    = base + "/9"
		members = item + "/members"
		team    = `{"data":{"id":"9","attributes":{"name":"Ops"}}}`
		renamed = `{"data":{"id":"9","attributes":{"name":"Admin"}}}`
		users   = `{"data":[{"id":"7","relationships":{"role":{"data":{"type":"customRoles","id":"5"}}}},{"id":"8","relationships":{"role":{"data":{"type":"predefinedRoles","id":"3"}}}}]}`
		body    = `{"name":"Ops","users":[{"id":7,"role":{"id":5}},{"id":8}]}`
	)
	c := orgMock(t,
		orgExchange{"POST " + base, body, 200, team},
		orgExchange{"GET " + item, "", 200, team}, orgExchange{"GET " + members, "", 200, users},
		orgExchange{"GET " + item, "", 200, team}, orgExchange{"GET " + members, "", 200, users},
		orgExchange{"GET " + item, "", 200, team}, orgExchange{"GET " + members, "", 200, users},
		orgExchange{"GET " + item, "", 200, team},
		orgExchange{"GET " + members, "", 200, users},
		orgExchange{"PUT " + item, `{"name":"Admin","users":[{"id":7,"role":{"id":5}},{"id":8,"role":{"id":3}}]}`, 200, renamed},
		orgExchange{"GET " + item, "", 200, renamed}, orgExchange{"GET " + members, "", 200, users},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{"GET " + members, "", 200, users},
		orgExchange{"PUT " + item, `{"name":"Admin","users":[]}`, 200, renamed},
		orgExchange{"GET " + item, "", 200, renamed}, orgExchange{"GET " + members, "", 200, `{"data":[]}`},
		orgExchange{"DELETE " + item, "", 404, ""},
	)
	r := &teamResource{client: c}
	assigned, diags := types.SetValueFrom(t.Context(), teamUserType, []teamUserModel{
		{ID: types.Int64Value(7), RoleID: types.Int64Value(5)},
		{ID: types.Int64Value(8)},
	})
	orgCheck(t, diags)
	m := teamResourceModel{Organization: types.StringValue("test"), Name: types.StringValue("Ops"), Users: assigned, Invites: types.SetNull(teamInviteType)}
	orgCreate(t, r, &m)
	if !m.Users.Equal(assigned) || !m.Invites.IsNull() {
		t.Fatal("create did not preserve role defaults or invitation inputs")
	}
	var imported teamResourceModel
	state := orgImport(t, r, "test/9", &imported)
	if !imported.Invites.IsNull() || len(imported.Users.Elements()) != 2 || imported.Users.Equal(assigned) {
		t.Fatal("import should recover all assignments from the membership index and leave original invites unknown to Forge")
	}
	lookup := teamDataSourceModel{Organization: m.Organization, ID: m.ID, Users: types.SetNull(teamUserType)}
	orgData(t, &teamDataSource{client: c}, &lookup)
	if !lookup.Users.Equal(imported.Users) {
		t.Fatal("team lookup must return current membership roles")
	}
	imported.Name = types.StringValue("Admin")
	cfg := imported
	cfg.Users = types.SetNull(teamUserType)
	state = orgUpdate(t, r, state, &imported, &cfg)
	if len(imported.Users.Elements()) != 2 {
		t.Fatal("unmanaged users lost during rename")
	}
	imported.Users = types.SetValueMust(teamUserType, nil)
	state = orgUpdate(t, r, state, &imported, &imported)
	if imported.Users.IsNull() || len(imported.Users.Elements()) != 0 {
		t.Fatal("failed to remove all members")
	}
	orgDelete(t, r, state)
}

func TestOrgTeamAssignmentValidation(t *testing.T) {
	users, diags := types.SetValueFrom(t.Context(), teamUserType, []teamUserModel{
		{ID: types.Int64Value(3), RoleID: types.Int64Value(1)},
		{ID: types.Int64Value(3), RoleID: types.Int64Value(2)},
	})
	orgCheck(t, diags)
	invites, diags := types.SetValueFrom(t.Context(), teamInviteType, []teamInviteModel{
		{Email: types.StringValue("user@example.org")},
		{Email: types.StringValue("USER@example.org")},
		{Email: types.StringValue("invalid")},
	})
	orgCheck(t, diags)
	r := &teamResource{}
	m := teamResourceModel{Organization: types.StringValue("test"), Name: types.StringValue("Team"), Users: users, Invites: invites}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config(orgPlan(t, r, &m))}, &resp)
	if len(resp.Diagnostics.Errors()) < 2 {
		t.Fatal("ambiguous or invalid team assignments should fail validation")
	}
	users, diags = types.SetValueFrom(t.Context(), teamUserType, []teamUserModel{{ID: types.Int64Unknown(), RoleID: types.Int64Unknown()}})
	orgCheck(t, diags)
	_, diags = teamBody(t.Context(), types.StringValue("Ops"), users, types.SetUnknown(teamInviteType))
	orgCheck(t, diags)
}

func TestOrgTeamMemberRoleLifecycle(t *testing.T) {
	const path = "/api/orgs/test/teams/9/members/8"
	const member = `{"data":{"id":"8","attributes":{"name":"Taylor","email":"t@example.org"},"relationships":{"role":{"data":{"id":"42","type":"customRoles"}}}}}`
	const sparse = `{"data":{"id":"8","attributes":{"name":"Taylor","email":"t@example.org"}}}`
	const removed = `{"data":{"id":"8","attributes":{"name":"Taylor","email":"t@example.org"},"relationships":{"role":{"data":null}}}}`
	c := orgMock(t,
		orgExchange{"PUT " + path, `{"role_id":42}`, 200, member},
		orgExchange{"GET " + path, "", 200, member},
		orgExchange{"GET " + path, "", 200, member},
		orgExchange{"GET " + path, "", 200, member},
		orgExchange{"PUT " + path, `{"role_id":44}`, 200, sparse},
		orgExchange{"GET " + path, "", 200, sparse},
		orgExchange{"GET /api/orgs/test/teams/9/members", "", 200, `{"data":[{"id":"8","relationships":{"role":{"data":{"id":"44"}}}}]}`},
		orgExchange{"GET " + path, "", 200, removed},
		orgExchange{"DELETE " + path, "", 204, ""},
	)
	r := &orgTeamMemberResource{client: c}
	m := orgTeamMemberResourceModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(9), ID: types.Int64Value(8), RoleID: types.Int64Value(42)}
	orgCreate(t, r, &m)
	var imported orgTeamMemberResourceModel
	state := orgImport(t, r, "test/9/8", &imported)
	if !imported.RoleID.Equal(m.RoleID) {
		t.Fatal("import failed to recover the role")
	}
	imported.RoleID = types.Int64Null()
	orgData(t, &orgTeamMemberDataSource{client: c}, &imported)
	if imported.RoleID.ValueInt64() != 42 {
		t.Fatal("member data source omitted role")
	}
	imported.RoleID = types.Int64Value(44)
	state = orgUpdate(t, r, state, &imported, &imported)
	if imported.RoleID.ValueInt64() != 44 {
		t.Fatal("a sparse response cleared the role")
	}
	if err := r.readInto(t.Context(), &imported); err != nil || !imported.RoleID.IsNull() {
		t.Fatalf("explicit null role should be observed: %v", err)
	}
	orgDelete(t, r, state)
}

func TestOrgTeamInvitationAcceptedWithoutBody(t *testing.T) {
	const base = "/api/orgs/test/teams/7/invites"
	const target = `{"id":"91","attributes":{"email":"ops@example.org"},"relationships":{"team":{"data":{"type":"teams","id":"7"}},"organization":{"data":{"id":"org-6"}},"role":{"data":{"type":"predefinedRoles","id":"3"}}}}`
	const existing = `{"id":"90","attributes":{"email":"ops@example.org"}}`
	const detail = `{"data":` + target + `}`
	c := orgMock(t,
		orgExchange{"GET " + base, "", 200, `{"data":[` + existing + `]}`},
		orgExchange{"POST " + base, `{"email":"ops@example.org","role_id":3}`, 202, ""},
		orgExchange{"GET " + base, "", 200, `{"data":[` + existing + `,{"id":"92","attributes":{"email":"another@example.org"}}],"meta":{"next_cursor":"page2"}}`},
		orgExchange{"GET " + base + "?page%5Bcursor%5D=page2", "", 200, `{"data":[` + target + `]}`},
		orgExchange{"GET " + base + "/91", "", 200, detail},
		orgExchange{"GET " + base + "/91", "", 200, `{"data":{"id":"91","attributes":{"email":"ops@example.org"},"relationships":{"organization":{"data":{"id":"org-6"}}}}}`},
		orgExchange{"GET " + base + "?include=role,team,organization", "", 200, `{"data":[` + existing + `,{"id":"91","relationships":{"role":{"data":{"id":"3"}}}}]}`},
		orgExchange{"GET " + base + "/91", "", 200, detail},
		orgExchange{"DELETE " + base + "/91", "", 204, ""},
	)
	r := &orgTeamInviteResource{client: c}
	m := orgTeamInviteResourceModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(7), RoleID: types.Int64Value(3), Email: types.StringValue("ops@example.org")}
	orgCreate(t, r, &m)
	if m.ID.ValueInt64() != 91 || m.OrganizationID.ValueString() != "org-6" {
		t.Fatal("incorrect invitation or organization ID")
	}
	var imported orgTeamInviteResourceModel
	state := orgImport(t, r, "test/7/91", &imported)
	if !imported.RoleID.Equal(m.RoleID) || !imported.OrganizationID.Equal(m.OrganizationID) {
		t.Fatal("import lost the invitation role or the original organization link")
	}
	imported.RoleID = types.Int64Null()
	orgData(t, &orgTeamInviteDataSource{client: c}, &imported)
	if imported.RoleID.ValueInt64() != 3 || imported.OrganizationID.ValueString() != "org-6" {
		t.Fatal("invitation lookup omitted the role or organization")
	}
	orgDelete(t, r, state)
}

func TestOrgTeamInvitationAmbiguousReadback(t *testing.T) {
	const base = "/api/orgs/test/teams/7/invites"
	c := orgMock(t,
		orgExchange{"GET " + base, "", 200, `{"data":[]}`},
		orgExchange{"POST " + base, `{"email":"ops@example.org","role_id":3}`, 202, ""},
		orgExchange{"GET " + base, "", 200, `{"data":[{"id":"4","attributes":{"email":"ops@example.org"}},{"id":"5","attributes":{"email":"ops@example.org"}}]}`},
	)
	r := &orgTeamInviteResource{client: c}
	m := orgTeamInviteResourceModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(7), RoleID: types.Int64Value(3), Email: types.StringValue("ops@example.org")}
	plan := orgPlan(t, r, &m)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Plan: plan, Config: tfsdk.Config(plan)}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("ambiguous invitations must not be adopted")
	}
}

func TestOrgTeamUnknownAssignmentCannotClearMembers(t *testing.T) {
	r := &teamResource{client: orgMock(t)}
	m := teamResourceModel{Organization: types.StringValue("test"), Name: types.StringValue("Ops"), ID: types.Int64Value(4), Invites: types.SetNull(teamInviteType)}
	users, diags := types.SetValueFrom(t.Context(), teamUserType, []teamUserModel{{ID: types.Int64Value(7), RoleID: types.Int64Value(1)}})
	orgCheck(t, diags)
	m.Users = users
	prior := tfsdk.State(orgPlan(t, r, &m))
	m.Users, diags = types.SetValueFrom(t.Context(), teamUserType, []teamUserModel{{ID: types.Int64Unknown()}})
	orgCheck(t, diags)
	plan := orgPlan(t, r, &m)
	req := resource.UpdateRequest{State: prior, Plan: plan, Config: tfsdk.Config(plan)}
	var validation resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: req.Config}, &validation)
	orgCheck(t, validation.Diagnostics)
	resp := resource.UpdateResponse{State: prior}
	r.Update(t.Context(), req, &resp)
	if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
		t.Fatal("unresolved assignments must never be treated as an empty membership set during apply")
	}
}

func TestOrgTeamInvalidReference(t *testing.T) {
	for _, tc := range []struct {
		r     resource.ResourceWithValidateConfig
		model any
	}{
		{&orgTeamMemberResource{}, &orgTeamMemberResourceModel{TeamID: types.Int64Value(3), ID: types.Int64Value(4), RoleID: types.Int64Value(-1)}},
		{&orgTeamInviteResource{}, &orgTeamInviteResourceModel{TeamID: types.Int64Value(3), RoleID: types.Int64Value(4), Email: types.StringValue("invalid")}},
		{&orgTeamRecipeShareResource{}, &orgTeamRecipeShareResourceModel{TeamID: types.Int64Value(0), RecipeID: types.Int64Value(1)}},
		{&orgTeamServerShareResource{}, &orgTeamServerShareModel{TeamID: types.Int64Value(4), ServerID: types.Int64Value(0), TagIDs: types.SetNull(types.StringType), PHPVersionIDs: types.SetNull(types.StringType)}},
		{&orgTeamServerCredentialShareResource{}, &orgServerCredentialResourceModel{TeamID: types.Int64Value(4), CredentialID: types.Int64Value(-1)}},
	} {
		var validation resource.ValidateConfigResponse
		tc.r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config(orgPlan(t, tc.r, tc.model))}, &validation)
		if !validation.Diagnostics.HasError() {
			t.Errorf("%T accepted an invalid ID or email", tc.r)
		}
	}
}

func TestOrgTeamInvitationChecksIdentity(t *testing.T) {
	const item = "GET /api/orgs/test/teams/7/invites/91"
	c := orgMock(t,
		orgExchange{item, "", 200, `{"data":{"id":"92","attributes":{"email":"ops@example.org"}}}`},
		orgExchange{item, "", 200, `{"data":{"id":"91","attributes":{"email":"ops@example.org"},"relationships":{"team":{"data":{"id":"8"}}}}}`},
		orgExchange{item, "", 200, `{"data":{"id":"91","attributes":{"email":"ops@example.org"},"relationships":{"organization":{"data":null},"team":{"data":{"id":"7"}}}}}`},
		orgExchange{"GET /api/orgs/test/teams/7/invites?include=role,team,organization", "", 200, `{"data":[{"id":"91","relationships":{"organization":{"data":{"id":"5"}},"role":{"data":{"id":"4"}}}}]}`},
	)
	r := &orgTeamInviteResource{client: c}
	m := orgTeamInviteResourceModel{
		Organization: types.StringValue("test"), TeamID: types.Int64Value(7), ID: types.Int64Value(91), RoleID: types.Int64Value(3), Email: types.StringValue("Ops@example.org"),
	}
	for _, scenario := range []string{"wrong invitation", "wrong team"} {
		if err := r.readInto(t.Context(), &m); err == nil {
			t.Errorf("accepted a response with the %s", scenario)
		}
	}
	if err := r.readInto(t.Context(), &m); err != nil || !m.OrganizationID.IsNull() || m.RoleID.ValueInt64() != 4 || m.Email.ValueString() != "Ops@example.org" {
		t.Fatalf("unexpected normalized invitation: %v", err)
	}
}
