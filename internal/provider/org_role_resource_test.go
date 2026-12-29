package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgRolePermissionsAndImport(t *testing.T) {
	const (
		base     = "/api/orgs/test/roles"
		item     = base + "/7"
		role     = `{"data":{"id":"7","attributes":{"name":"Ops"}}}`
		renamed  = `{"data":{"id":"7","attributes":{"name":"Team"}}}`
		perms    = `{"data":[{"id":"11","attributes":{"name":"server:view"}}],"meta":{"next_cursor":"more"}}`
		last     = `{"data":[{"id":"12","attributes":{"name":"site:manage-deploys"}}]}`
		getPerms = "GET " + item + "/permissions"
		getLast  = getPerms + "?page%5Bcursor%5D=more"
	)
	c := orgMock(t,
		orgExchange{"POST " + base, `{"name":"Ops","permissions":["server:view","site:manage-deploys"]}`, 200, role},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"PUT " + item, `{"name":"Ops","description":"Deployers","permissions":["server:view","site:manage-deploys"]}`, 200, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"PUT " + item, `{"name":"Team","permissions":["server:view","site:manage-deploys"]}`, 200, renamed},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{getPerms, "", 200, perms}, orgExchange{getLast, "", 200, last},
		orgExchange{"PUT " + item, `{"name":"Team","permissions":[]}`, 200, renamed},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{getPerms, "", 200, `{"data":[]}`},
		orgExchange{"DELETE " + item, "", 202, ""},
		orgExchange{"GET " + item, "", 404, ""},
	)
	r := &orgRoleResource{client: c}
	expected, err := orgStringSet(t.Context(), []string{"site:manage-deploys", "server:view"})
	if err != nil {
		t.Fatal(err)
	}
	m := orgRoleResourceModel{
		Organization: types.StringValue("test"), Name: types.StringValue("Ops"),
		Permissions: expected, Description: types.StringValue("Deployers"),
	}
	orgCreate(t, r, &m)
	if m.ID.ValueString() != "7" || !m.Permissions.Equal(expected) || m.Description.ValueString() != "Deployers" {
		t.Fatal("role attributes were lost during creation")
	}
	var imported orgRoleResourceModel
	state := orgImport(t, r, "test/7", &imported)
	if !imported.Permissions.Equal(expected) || !imported.Description.IsNull() {
		t.Fatal("import lost permission names or fabricated a description")
	}
	imported.Name = types.StringValue("Team")
	config := imported
	config.Permissions = types.SetNull(types.StringType)
	state = orgUpdate(t, r, state, &imported, &config)
	if !imported.Permissions.Equal(expected) {
		t.Fatal("unmanaged permissions were overwritten by a rename")
	}
	imported.Permissions = types.SetValueMust(types.StringType, nil)
	state = orgUpdate(t, r, state, &imported, &imported)
	if imported.Permissions.IsNull() || len(imported.Permissions.Elements()) != 0 {
		t.Fatal("explicit empty permissions lost")
	}
	orgDelete(t, r, state)
}

func TestOrgRoleErrorsKeepIdentity(t *testing.T) {
	c := orgMock(t,
		orgExchange{"POST /api/orgs/test/roles", `{"name":"Ops"}`, 200, `{"data":{"id":"8"}}`},
		orgExchange{"GET /api/orgs/test/roles/8/permissions", "", 200, `{"data":[]}`},
		orgExchange{"PUT /api/orgs/test/roles/8", `{"name":"Ops","description":"Team"}`, 422, `{"detail":"untrusted response"}`},
		orgExchange{"GET /api/orgs/test/roles/8", "", 200, `{"data":{"id":"8","attributes":{"name":"Ops"}}}`},
		orgExchange{"GET /api/orgs/test/roles/8/permissions", "", 404, ""},
		orgExchange{"GET /api/orgs/test/roles/8", "", 404, ""},
	)
	r := &orgRoleResource{client: c}
	m := orgRoleResourceModel{Organization: types.StringValue("test"), Name: types.StringValue("Ops"), Permissions: types.SetNull(types.StringType), Description: types.StringValue("Team")}
	plan := orgPlan(t, r, &m)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Plan: plan, Config: tfsdk.Config(plan)}, &resp)
	if !resp.Diagnostics.HasError() || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "untrusted response") {
		t.Fatal("missing or unsafe diagnostics after partial create")
	}
	for _, fragment := range []string{"422", "role ID 8", "permissions", "import test/8", "absent from state"} {
		if !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), fragment) {
			t.Errorf("missing role recovery guidance %q", fragment)
		}
	}
	orgCheck(t, resp.State.Get(t.Context(), &m))
	if m.ID.ValueString() != "8" || !m.Description.IsNull() {
		t.Fatal("partial create should keep the ID without claiming the rejected description")
	}
	read := resource.ReadResponse{State: resp.State}
	r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &read)
	if !read.Diagnostics.HasError() || read.State.Raw.IsNull() {
		t.Fatal("a permissions 404 is not a missing role")
	}
	read = resource.ReadResponse{State: resp.State}
	r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &read)
	orgCheck(t, read.Diagnostics)
	if !read.State.Raw.IsNull() {
		t.Fatal("missing role still in state")
	}
}

func TestOrgRoleDataSources(t *testing.T) {
	c := orgMock(t,
		orgExchange{"GET /api/orgs/test/roles/3", "", 200, `{"data":{"id":"3","attributes":{"name":"Ops"}}}`},
		orgExchange{"GET /api/orgs/test/roles/3/permissions", "", 200, `{"data":[{"id":"4","attributes":{"name":"server:view"}}]}`},
		orgExchange{"GET /api/predefined-roles/3", "", 200, `{"data":{"id":"3","attributes":{"name":"Staff"},"relationships":{"permissions":{"data":[{"id":"4"}]}}},"included":[{"id":"5","type":"permissions","attributes":{"name":"billing:manage"}},{"id":"4","type":"permissions","attributes":{"name":"server:view"}}]}`},
		orgExchange{"GET /api/predefined-roles/1", "", 200, `{"data":{"id":"1","attributes":{"name":"Team"},"relationships":{"permissions":{"data":[{"id":"4"}]}}}}`},
		orgExchange{"GET /api/permissions", "", 200, `{"data":[{"id":"4","attributes":{"name":"server:view"}}]}`},
		orgExchange{"GET /api/predefined-roles/2", "", 200, `{"data":{"id":"2","attributes":{"name":"Admin"}}}`},
		orgExchange{"GET /api/predefined-roles?include=permissions", "", 200, `{"data":[{"id":"1","relationships":{"permissions":{"data":[]}}}],"meta":{"next_cursor":"more"}}`},
		orgExchange{"GET /api/predefined-roles?include=permissions&page%5Bcursor%5D=more", "", 200, `{"data":[{"id":"2","relationships":{"permissions":{"data":[{"id":"4"}]}}}],"included":[{"id":"4","type":"permissions","attributes":{"name":"server:view"}}]}`},
		orgExchange{"GET /api/permissions/4", "", 200, `{"data":{"id":"4","attributes":{"name":"server:view"}}}`},
	)
	m := orgRoleDataSourceModel{Organization: types.StringValue("test"), ID: types.StringValue("3"), Permissions: types.SetNull(types.StringType)}
	orgData(t, &orgRoleDataSource{client: c}, &m)
	expected, err := orgStringSet(t.Context(), []string{"server:view"})
	if err != nil || !m.Permissions.Equal(expected) {
		t.Fatalf("incorrect custom permissions: %v", err)
	}
	for _, id := range []int64{3, 1, 2} {
		builtin := predefinedRoleDataSourceModel{ID: types.Int64Value(id), Permissions: types.SetNull(types.StringType), PermissionIDs: types.SetNull(types.StringType)}
		orgData(t, &predefinedRoleDataSource{client: c}, &builtin)
		if !builtin.Permissions.Equal(expected) || len(builtin.PermissionIDs.Elements()) != 1 {
			t.Fatal("predefined role should include only its linked permissions")
		}
	}
	permission := permissionDataSourceModel{ID: types.Int64Value(4)}
	orgData(t, &permissionDataSource{client: c}, &permission)
	if permission.Name.ValueString() != "server:view" {
		t.Fatal("unexpected permission name")
	}
}

func TestOrgRolePermissionValidation(t *testing.T) {
	r := &orgRoleResource{}
	for _, test := range []struct {
		name        string
		permissions []string
		invalid     bool
	}{
		{"Ops", []string{"resources:manage-buckets", "resources:manage-databases", "server:web-terminal", "site:manage-integrations", "storage:manage"}, false},
		{"Viewer", []string{}, false},
		{strings.Repeat("ø", 50), nil, false},
		{strings.Repeat("ø", 51), nil, true},
		{"Invalid", []string{"server:everything"}, true},
	} {
		permissions, err := orgStringSet(t.Context(), test.permissions)
		if err != nil {
			t.Fatal(err)
		}
		config := orgRoleResourceModel{Organization: types.StringValue("test"), Name: types.StringValue(test.name), Permissions: permissions}
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config(orgPlan(t, r, &config))}, &resp)
		if resp.Diagnostics.HasError() != test.invalid {
			t.Errorf("unexpected validation for %q: %v", test.name, resp.Diagnostics)
		}
	}
}

func TestOrgRoleDescriptionUpdateAndClear(t *testing.T) {
	const item = "/api/orgs/test/roles/7"
	const role = `{"data":{"id":"7","attributes":{"name":"Ops"}}}`
	c := orgMock(t,
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item + "/permissions", "", 200, `{"data":[]}`},
		orgExchange{"PUT " + item, `{"name":"Ops","permissions":[],"description":"Release staff"}`, 200, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item + "/permissions", "", 200, `{"data":[]}`},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item + "/permissions", "", 200, `{"data":[]}`},
		orgExchange{"PUT " + item, `{"name":"Ops","permissions":[],"description":""}`, 200, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item + "/permissions", "", 200, `{"data":[]}`},
	)
	r := &orgRoleResource{client: c}
	m := orgRoleResourceModel{Organization: types.StringValue("test"), ID: types.StringValue("7"), Name: types.StringValue("Ops"), Permissions: types.SetValueMust(types.StringType, nil)}
	prior := tfsdk.State(orgPlan(t, r, &m))
	m.Description = types.StringValue("Release staff")
	cfg := m
	cfg.Permissions = types.SetNull(types.StringType)
	state := orgUpdate(t, r, prior, &m, &cfg)
	if !m.Description.Equal(cfg.Description) {
		t.Fatal("refresh lost a write-only role description")
	}
	cfg.Description = types.StringNull()
	m.Description = cfg.Description
	orgUpdate(t, r, state, &m, &cfg)
	if !m.Description.IsNull() {
		t.Fatal("cleared description still present")
	}
}

// An accepted role or description write cannot establish the effective
// permissions. Stop on either side of the PUT if the permission check fails.
func TestOrgRoleConfirmationRequiresPermissionRead(t *testing.T) {
	const base = "/api/orgs/test/roles"
	const item = base + "/8"
	const permissions = item + "/permissions"
	for _, phase := range []string{"before", "after"} {
		t.Run(phase, func(t *testing.T) {
			steps := []orgExchange{{"POST " + base, `{"name":"Ops"}`, 201, `{"data":{"id":"8"}}`}}
			if phase == "after" {
				steps = append(steps,
					orgExchange{"GET " + permissions, "", 200, `{"data":[]}`},
					orgExchange{"PUT " + item, `{"name":"Ops","description":"Team"}`, 204, ""},
					orgExchange{"GET " + item, "", 200, `{"data":{"id":"8","attributes":{"name":"Ops"}}}`},
				)
			}
			steps = append(steps, orgExchange{"GET " + permissions, "", 503, `{"detail":"untrusted response"}`})
			r := &orgRoleResource{client: orgMock(t, steps...)}
			created := serverCreate(t, r, `{"organization":"test","name":"Ops","description":"Team"}`)
			if !created.Diagnostics.HasError() || created.Diagnostics.WarningsCount() != 0 || created.State.Raw.IsNull() {
				t.Fatal("unconfirmed access was accepted or lost its role ID")
			}
			detail := created.Diagnostics.Errors()[0].Detail()
			if !strings.Contains(detail, "503") || !strings.Contains(detail, "import test/8") || strings.Contains(detail, "untrusted response") {
				t.Fatal("missing or unsafe recovery guidance")
			}
		})
	}
}
