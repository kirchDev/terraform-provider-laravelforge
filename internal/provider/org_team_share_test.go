package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgCredentialShareMigration(t *testing.T) {
	const (
		base        = "/api/orgs/test/teams/9/server-credentials"
		cred        = `{"id":"13","type":"serverCredentials","attributes":{"name":"Cloud","provider":"aws","in_use":true}}`
		credentials = `{"data":[` + cred + `]}`
	)
	c := orgMock(t,
		orgExchange{"POST " + base, `{"credential_id":13}`, 201, `{"data":` + cred + `}`},
		orgExchange{"GET " + base, "", 200, `{"data":[{"id":"1","attributes":{"name":"other"}}],"meta":{"next_cursor":"page2"}}`},
		orgExchange{"GET " + base + "?page%5Bcursor%5D=page2", "", 200, credentials},
		orgExchange{"GET " + base, "", 200, `{"data":[{"id":"13"}]}`},
		orgExchange{"GET /api/orgs/test/server-credentials/13", "", 200, `{"data":` + cred + `}`},
		orgExchange{"GET " + base, "", 200, credentials},
		orgExchange{"GET /api/orgs/test/server-credentials/13", "", 200, `{"data":` + cred + `}`},
		orgExchange{"GET /api/orgs/test/server-credentials/13", "", 200, `{"data":` + cred + `}`},
		orgExchange{"DELETE " + base + "/13", "", 202, ""},
		orgExchange{"GET " + base, "", 200, `{"data":[]}`},
	)
	legacy := &orgServerCredentialResource{client: c}
	m := orgServerCredentialResourceModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(9), CredentialID: types.Int64Value(13)}
	source := orgCreate(t, legacy, &m)
	if m.Name.ValueString() != "Cloud" || !m.InUse.ValueBool() {
		t.Fatal("incorrect team credential")
	}
	current := &orgTeamServerCredentialShareResource{orgServerCredentialResource: *legacy}
	var oldSchema, newSchema resource.SchemaResponse
	legacy.Schema(t.Context(), resource.SchemaRequest{}, &oldSchema)
	current.Schema(t.Context(), resource.SchemaRequest{}, &newSchema)
	if oldSchema.Schema.DeprecationMessage == "" || newSchema.Schema.DeprecationMessage != "" {
		t.Fatal("only the original credential share name should be deprecated")
	}
	if !strings.Contains(oldSchema.Schema.MarkdownDescription, "laravelforge_org_team_server_credential_share") || strings.Contains(newSchema.Schema.MarkdownDescription, "Deprecated") {
		t.Fatal("only the original credential share documentation should direct users to its replacement")
	}
	var alias, lookup datasource.SchemaResponse
	NewCredentialDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &alias)
	NewOrgServerCredentialDataSource().Schema(t.Context(), datasource.SchemaRequest{}, &lookup)
	if alias.Schema.DeprecationMessage == "" || !strings.Contains(alias.Schema.MarkdownDescription, "laravelforge_org_server_credential") ||
		lookup.Schema.DeprecationMessage != "" || strings.Contains(lookup.Schema.MarkdownDescription, "Deprecated") {
		t.Fatal("only the short credential lookup name should be deprecated")
	}
	move := current.MoveState(t.Context())[0]
	req := resource.MoveStateRequest{SourceProviderAddress: "registry.opentofu.org/kirchdev/laravelforge", SourceTypeName: "laravelforge_org_server_credential", SourceState: &source}
	resp := resource.MoveStateResponse{TargetState: tfsdk.State{Schema: newSchema.Schema}}
	move.StateMover(t.Context(), req, &resp)
	orgCheck(t, resp.Diagnostics)
	if !resp.TargetState.Raw.Equal(source.Raw) {
		t.Fatal("state move modified the team share")
	}
	req.SourceProviderAddress = "registry.terraform.io/other/laravelforge"
	var ignored resource.MoveStateResponse
	move.StateMover(t.Context(), req, &ignored)
	if ignored.TargetState.Raw.Type() != nil || ignored.Diagnostics.HasError() {
		t.Fatal("state from an unrelated provider was accepted")
	}
	var imported orgServerCredentialResourceModel
	state := orgImport(t, current, "test/9/13", &imported)
	if !state.Raw.Equal(source.Raw) {
		t.Fatal("import did not reproduce the original share")
	}
	query := orgServerCredentialResourceModel{Organization: m.Organization, TeamID: m.TeamID, CredentialID: m.CredentialID}
	orgData(t, &orgTeamServerCredentialShareDataSource{client: c}, &query)
	if !query.Name.Equal(m.Name) {
		t.Fatal("credential share data source returned a different credential")
	}
	for _, d := range []datasource.DataSource{
		&orgServerCredentialDataSource{client: c}, &credentialDataSource{orgServerCredentialDataSource: orgServerCredentialDataSource{client: c}},
	} {
		data := orgServerCredentialDataSourceModel{Organization: m.Organization, ID: m.CredentialID}
		orgData(t, d, &data)
		if !data.Name.Equal(m.Name) {
			t.Fatal("credential lookup disagreed across aliases")
		}
	}
	orgDelete(t, current, state)
}

func TestOrgTeamServerShareUsesResourceID(t *testing.T) {
	const base = "/api/orgs/test/teams/9/servers"
	const servers = `{"data":[{"id":"5","attributes":{"id":12}},{"id":"12","attributes":{"name":"app","ssh_port":2222,"provider":"aws","is_ready":true,"php_cli_version":"php86","credential_id":5,"connection_status":null},"relationships":{"tags":{"data":[{"type":"tags","id":"7"}]},"phpVersions":{"data":[]}}}]}`
	c := orgMock(t,
		orgExchange{"POST " + base, `{"server_id":12}`, 202, ""},
		orgExchange{"GET " + base, "", 200, servers},
		orgExchange{"GET " + base, "", 200, servers},
		orgExchange{"GET " + base, "", 200, servers},
		orgExchange{"GET " + base, "", 200, `{"data":[]}`},
		orgExchange{"DELETE " + base + "/12", "", 204, ""},
		orgExchange{"GET " + base, "", 404, ""},
	)
	r := &orgTeamServerShareResource{client: c}
	m := orgTeamServerShareModel{
		Organization: types.StringValue("test"), ServerID: types.Int64Value(12), TeamID: types.Int64Value(9),
		TagIDs: types.SetNull(types.StringType), PHPVersionIDs: types.SetNull(types.StringType),
	}
	orgCreate(t, r, &m)
	if m.ServerID.ValueInt64() != 12 || m.Name.ValueString() != "app" || m.SSHPort.ValueInt64() != 2222 || !m.ConnectionStatus.IsNull() || len(m.TagIDs.Elements()) != 1 || m.PHPVersionIDs.IsNull() {
		t.Fatal("unexpected server share attributes or relationships")
	}
	var imported orgTeamServerShareModel
	state := orgImport(t, r, "test/9/12", &imported)
	orgData(t, &orgTeamServerShareDataSource{client: c}, &imported)
	if imported.PHPCLIVersion.ValueString() != "php86" || imported.CredentialID.ValueInt64() != 5 {
		t.Fatal("server metadata lost on lookup")
	}
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	orgCheck(t, resp.Diagnostics)
	if !resp.State.Raw.IsNull() {
		t.Fatal("removed server share still tracked")
	}
	orgDelete(t, r, state)
}

func TestOrgRecipeAndShare(t *testing.T) {
	const base = "/api/orgs/test/recipes"
	const shares = "/api/orgs/test/teams/7/recipes"
	const first = `{"data":{"id":"55","attributes":{"name":"Install","user":"forge","script":"echo start"}}}`
	const updated = `{"id":"55","attributes":{"name":"Finish","user":"root","script":"echo done"}}`
	c := orgMock(t,
		orgExchange{"POST " + base, `{"name":"Install","user":"forge","script":"echo start","team_id":4}`, 200, first},
		orgExchange{"GET " + base + "/55", "", 200, first},
		orgExchange{"PUT " + base + "/55", `{"name":"Finish","user":"root","script":"echo done"}`, 200, `{"data":` + updated + `}`},
		orgExchange{"GET " + base + "/55", "", 200, `{"data":` + updated + `}`},
		orgExchange{"GET " + base + "/55", "", 200, `{"data":` + updated + `}`},
		orgExchange{"GET " + base + "/55", "", 200, `{"data":` + updated + `}`},
		orgExchange{"POST " + shares, `{"recipe_id":55}`, 201, `{"data":` + updated + `}`},
		orgExchange{"GET " + shares, "", 200, `{"data":[` + updated + `]}`},
		orgExchange{"GET " + shares, "", 200, `{"data":[` + updated + `]}`},
		orgExchange{"GET " + shares, "", 200, `{"data":[` + updated + `]}`},
		orgExchange{"DELETE " + shares + "/55", "", 204, ""},
		orgExchange{"GET " + shares, "", 200, `{"data":[]}`},
		orgExchange{"DELETE " + base + "/55", "", 204, ""},
	)
	r := &recipeResource{client: c}
	m := recipeResourceModel{Organization: types.StringValue("test"), Name: types.StringValue("Install"), User: types.StringValue("forge"), Script: types.StringValue("echo start"), TeamID: types.Int64Value(4)}
	state := orgCreate(t, r, &m)
	m.Name, m.User, m.Script = types.StringValue("Finish"), types.StringValue("root"), types.StringValue("echo done")
	state = orgUpdate(t, r, state, &m, &m)
	if m.TeamID.ValueInt64() != 4 {
		t.Fatal("initial recipe team lost after update")
	}
	var imported recipeResourceModel
	orgImport(t, r, "test/55/4", &imported)
	if !imported.TeamID.Equal(m.TeamID) {
		t.Fatal("missing initial team from extended import")
	}
	orgImport(t, r, "test/55", &imported)
	if !imported.TeamID.IsNull() {
		t.Fatal("classic import fabricated an initial team")
	}
	share := &orgTeamRecipeShareResource{client: c}
	s := orgTeamRecipeShareResourceModel{Organization: m.Organization, TeamID: types.Int64Value(7), RecipeID: m.ID}
	orgCreate(t, share, &s)
	shareState := orgImport(t, share, "test/7/55", &s)
	orgData(t, &orgTeamRecipeShareDataSource{client: c}, &s)
	if !s.Script.Equal(m.Script) || !s.User.Equal(m.User) {
		t.Fatal("team share returned incorrect recipe")
	}
	orgDelete(t, share, shareState)
	orgDelete(t, r, state)
}

func TestOrgRecipeRenameDoesNotReplayScript(t *testing.T) {
	c := orgMock(t,
		orgExchange{"PUT /api/orgs/test/recipes/6", `{"name":"New"}`, 200, ""},
		orgExchange{"GET /api/orgs/test/recipes/6", "", 200, `{"data":{"id":"6","attributes":{"name":"New","user":"forge","script":"echo example"}}}`},
	)
	r := &recipeResource{client: c}
	m := recipeResourceModel{
		Organization: types.StringValue("test"), ID: types.Int64Value(6), TeamID: types.Int64Value(7),
		Name: types.StringValue("Old"), User: types.StringValue("forge"), Script: types.StringValue("echo example"),
	}
	prior := tfsdk.State(orgPlan(t, r, &m))
	m.Name = types.StringValue("New")
	orgUpdate(t, r, prior, &m, &m)
	m.User = types.StringValue("unsupported")
	var validation resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config(orgPlan(t, r, &m))}, &validation)
	if !validation.Diagnostics.HasError() {
		t.Fatal("unsupported recipe user accepted")
	}
}

func TestOrgTeamShareDetailsCannotEvictMembership(t *testing.T) {
	const base = "/api/orgs/test/teams/9/server-credentials"
	c := orgMock(t,
		orgExchange{"GET " + base, "", 200, `{"data":[{"id":"13"}]}`},
		orgExchange{"GET /api/orgs/test/server-credentials/13", "", 404, ""},
		orgExchange{"GET " + base, "", 200, `{"data":[{"attributes":{"name":"Cloud"}}]}`},
	)
	r := &orgServerCredentialResource{client: c}
	m := orgServerCredentialResourceModel{
		Organization: types.StringValue("test"), TeamID: types.Int64Value(9), CredentialID: types.Int64Value(13), Name: types.StringValue("Cloud"),
	}
	prior := tfsdk.State(orgPlan(t, r, &m))
	for _, scenario := range []string{"missing detail", "unidentified index item"} {
		resp := resource.ReadResponse{State: prior}
		r.Read(t.Context(), resource.ReadRequest{State: prior}, &resp)
		if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
			t.Errorf("%s must not remove the team share", scenario)
		}
	}
}

func TestOrgRecipeSensitiveInputsAndOutput(t *testing.T) {
	c := orgMock(t,
		orgExchange{"GET /api/orgs/test/recipes/6/runs/9", "", 200, `{"data":{"id":"9","attributes":{"recipe_id":6,"server_id":7,"executed_by":null,"status":"running","output":"example","finished_at":null}}}`},
	)
	m := orgRecipeRunDataSourceModel{Organization: types.StringValue("test"), Recipe: types.Int64Value(6), ID: types.Int64Value(9)}
	orgData(t, &orgRecipeRunDataSource{client: c}, &m)
	if m.ServerID.ValueInt64() != 7 || m.Output.ValueString() != "example" || !m.ExecutedBy.IsNull() || !m.FinishedAt.IsNull() {
		t.Fatal("incorrect recipe log or missing nullable fields")
	}
	for _, r := range []resource.Resource{NewRecipeResource(), NewOrgTeamRecipeShareResource()} {
		var resp resource.SchemaResponse
		r.Schema(t.Context(), resource.SchemaRequest{}, &resp)
		if !resp.Schema.Attributes["script"].IsSensitive() {
			t.Errorf("%T exposes its script", r)
		}
	}
	for d, field := range map[datasource.DataSource]string{
		NewRecipeDataSource(): "script", NewOrgTeamRecipeShareDataSource(): "script", NewOrgRecipeRunDataSource(): "output",
	} {
		var resp datasource.SchemaResponse
		d.Schema(t.Context(), datasource.SchemaRequest{}, &resp)
		if !resp.Schema.Attributes[field].IsSensitive() {
			t.Errorf("%T exposes %s", d, field)
		}
	}
}
