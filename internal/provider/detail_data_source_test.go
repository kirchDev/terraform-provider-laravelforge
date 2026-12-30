package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestDetailDataSourceReads(t *testing.T) {
	const org = "/api/orgs/test"
	const server = org + "/servers/7"
	const site = server + "/sites/9"
	const serverConfig = `"organization":"test","server_id":7`
	const siteConfig = serverConfig + `,"site_id":9`
	for _, tc := range []struct {
		source                    datasource.DataSource
		args, route, attrs, field string
		want                      any
	}{
		{NewCurrentUserDataSource(), "", "/api/user", `"name":"Alex","email":"alex@example.com"`, "email", "alex@example.com"},
		{NewOrganizationDataSource(), `"organization":"test"`, org, `"name":"Example","slug":"test"`, "slug", "test"},
		{NewForgeRecipeDataSource(), `"id":5`, "/api/forge-recipes/5", `"name":"Check","user":"forge","script":"php -v"`, "script", "php -v"},
		{NewProviderDataSource(), `"id":5`, "/api/providers/5", `"name":"Cloud","slug":"cloud","currency":"EUR","currency_symbol":"€","default_region_code":"eu"`, "default_region_code", "eu"},
		{NewProviderRegionDataSource(), `"provider_id":3,"id":5`, "/api/providers/3/regions/5", `"name":"Zone","code":"eu","alternate_code":"central"`, "alternate_code", "central"},
		{NewRegionDataSource(), `"provider_id":3,"id":5`, "/api/providers/3/regions/5", `"name":"Zone","code":"eu","alternate_code":null`, "alternate_code", nil},
		{NewDatabaseUserDataSource(), serverConfig + `,"id":5`, server + "/database/users/5", `"name":"dbuser","status":"installed"`, "name", "dbuser"},
		{NewServerLogDataSource(), serverConfig + `,"key":"app log"`, server + "/logs/app%20log", `"content":"line 1\nline 2\n"`, "content", "line 1\nline 2\n"},
		{NewServerPHPMaxExecutionTimeDataSource(), serverConfig, server + "/php/max-execution-time", `"max_execution_time":0`, "max_execution_time", 0},
		{NewServerPhpMaxUploadSizeDataSource(), serverConfig, server + "/php/max-upload-size", `"max_upload_size":64`, "max_upload_size", 64},
		{NewSecurityRuleDataSource(), siteConfig + `,"id":5`, site + "/security-rules/5", `"name":"Preview","status":"installed","path":"/preview"`, "path", "/preview"},
		{NewSiteDeployHookDataSource(), siteConfig, site + "/deployments/deploy-hook", `"url":"https://hooks.example.com/test"`, "url", "https://hooks.example.com/test"},
		{NewSiteDeployKeyDataSource(), siteConfig, site + "/deploy-key", `"key":null`, "key", nil},
		{NewSiteDeployScriptDataSource(), siteConfig, site + "/deployments/script", `"content":"php --version","auto_source":true`, "content", "php --version"},
		{NewSiteDeploymentStatusDataSource(), siteConfig, site + "/deployments/status", `"status":null,"started_at":null`, "status", nil},
		{NewSiteHealthcheckDataSource(), siteConfig, site + "/healthcheck", `"healthcheck_endpoint":"https://app.example.com/up"`, "healthcheck_endpoint", "https://app.example.com/up"},
		{NewSiteApplicationLogDataSource(), siteConfig, site + "/logs/application", `"content":"message"`, "content", "message"},
		{NewSiteNginxAccessLogDataSource(), siteConfig, site + "/logs/nginx-access", `"content":"requested"`, "content", "requested"},
		{NewSiteNginxErrorLogDataSource(), siteConfig, site + "/logs/nginx-error", `"content":"error"`, "content", "error"},
		{NewSiteNginxDataSource(), siteConfig, site + "/nginx", `"content":"server {}\n"`, "config", "server {}\n"},
	} {
		var meta datasource.MetadataResponse
		tc.source.Metadata(t.Context(), datasource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		t.Run(meta.TypeName, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"GET " + tc.route, "", 200, fmt.Sprintf(`{"data":{"type":"fixtures","id":"5","attributes":{%s}}}`, tc.attrs)},
				serverAPIStep{"GET " + tc.route, "", 403, `{"message":"synthetic-private-output"}`},
			)
			input := "{" + tc.args + "}"
			state := configuredDataRead(t, tc.source, c, input)
			key := path.Root(tc.field)
			switch want := tc.want.(type) {
			case int:
				var actual types.Int64
				checkServerDiags(t, state.GetAttribute(t.Context(), key, &actual))
				if !actual.Equal(types.Int64Value(int64(want))) {
					t.Errorf("unexpected numeric value at %s", key)
				}
			case string:
				stateString(t, state, key, want)
			case nil:
				var actual types.String
				checkServerDiags(t, state.GetAttribute(t.Context(), key, &actual))
				if !actual.IsNull() {
					t.Errorf("expected null at %s", key)
				}
			}
			assertDeniedRead(t, tc.source, input)
		})
	}
}

func assertDeniedRead(t *testing.T, d datasource.DataSource, input string) {
	t.Helper()
	var schema datasource.SchemaResponse
	d.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
	checkServerDiags(t, schema.Diagnostics)
	raw, err := tftypes.ValueFromJSONWithOpts([]byte(input), schema.Schema.Type().TerraformType(t.Context()), tftypes.ValueFromJSONOpts{})
	if err != nil {
		t.Fatal(err)
	}
	var response datasource.ReadResponse
	response.State.Schema = schema.Schema
	d.Read(t.Context(), datasource.ReadRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: raw}}, &response)
	if !response.Diagnostics.HasError() {
		t.Fatal("missing error for denied read")
	}
	for _, d := range response.Diagnostics {
		if strings.Contains(d.Summary()+d.Detail(), "synthetic-private-output") {
			t.Error("response body exposed in diagnostic")
		}
	}
}

// Older list-shaped data sources keep their names and nesting even after
// the addition of the configurable inventory queries.
func TestLegacyInventoryReads(t *testing.T) {
	const org = "/api/orgs/test"
	for _, tc := range []struct {
		source                                                      datasource.DataSource
		input, route, collection, wireType, attributes, field, want string
	}{
		{NewOrgRolePermissionDataSource(), `{"organization":"test","role":8}`, org + "/roles/8/permissions", "permissions", "permissions", `"name":"server:view"`, "name", "server:view"},
		{NewOrgServerCredentialLookupDataSource(), `{"organization":"test"}`, org + "/server-credentials", "credentials", "serverCredentials", `"name":"AWS","provider":"aws","in_use":true`, "cloud_provider", "aws"},
		{NewServerArchiveDataSource(), `{"organization":"test"}`, org + "/servers/archives", "servers", "servers", `"name":"Archived","provider":"aws","type":"web"`, "name", "Archived"},
		{NewSiteDomainConfigurationDataSource(), `{"organization":"test","server_id":7,"site_id":9,"domain_record_id":5}`, org + "/servers/7/sites/9/domains/5/configurations", "configurations", "configurations", `"type":"A","name":"@","value":"192.0.2.1","ttl":null`, "value", "192.0.2.1"},
	} {
		t.Run(tc.collection, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"GET " + tc.route, "", 200, `{"data":[],"links":{"next":"?page%5Bcursor%5D=abc"}}`},
				serverAPIStep{"GET " + tc.route + "?page%5Bcursor%5D=abc", "", 200, fmt.Sprintf(`{"data":[{"type":%q,"id":"5","attributes":{%s}}]}`, tc.wireType, tc.attributes)},
				serverAPIStep{"GET " + tc.route, "", 403, `{"message":"synthetic-private-output"}`},
			)
			state := configuredDataRead(t, tc.source, c, tc.input)
			stateString(t, state, path.Root(tc.collection).AtListIndex(0).AtName(tc.field), tc.want)
			assertDeniedRead(t, tc.source, tc.input)
		})
	}
}

// Forge documents /me and /user with the same UserResource and user:view
// permission. Exercise the alias with the exact transport and wire type used
// by current_user. The data source itself must issue only the canonical GET.
func TestCurrentUserMeAlias(t *testing.T) {
	const response = `{"data":{"type":"users","id":"7","attributes":{"name":"Alex","email":"alex@example.com","created_at":"2026-01-03T11:00:00Z","updated_at":null}}}`
	c := serverMockClient(t,
		serverAPIStep{"GET /api/me", "", 200, response},
		serverAPIStep{"GET /api/user", "", 200, response},
		serverAPIStep{"GET /api/me", "", 403, `{"message":"private-identity-detail"}`},
	)
	var alias currentUserAttributes
	id, err := c.Get(t.Context(), "/api/me", &alias)
	if err != nil || id != "7" || alias.Name != "Alex" || alias.Email != "alex@example.com" || alias.CreatedAt == nil || *alias.CreatedAt != "2026-01-03T11:00:00Z" || alias.UpdatedAt != nil {
		t.Fatalf("unexpected /me response: %v", err)
	}
	var canonical currentUserDataSourceModel
	state := serverDataRead(t, &currentUserDataSource{client: c}, `{}`)
	checkServerDiags(t, state.Get(t.Context(), &canonical))
	if canonical.ID.ValueString() != id || canonical.Name.ValueString() != alias.Name || canonical.Email.ValueString() != alias.Email || canonical.CreatedAt.ValueString() != *alias.CreatedAt || !canonical.UpdatedAt.IsNull() {
		t.Fatal("the current_user lookup and /me represent different users")
	}
	var denied currentUserAttributes
	id, err = c.Get(t.Context(), "/api/me", &denied)
	if err == nil || !strings.Contains(err.Error(), "403") || strings.Contains(err.Error(), "private-identity-detail") || id != "" || denied != (currentUserAttributes{}) {
		t.Fatal("denied /me request exposed user data or lost its error")
	}
}
