package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	ds "github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	rs "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func TestPathValidatorsRegistered(t *testing.T) {
	ctx := t.Context()
	provider := New("test")()
	check := func(name, key string, a any) {
		t.Helper()
		var required, ready bool
		switch v := a.(type) {
		case ds.StringAttribute:
			required, ready = v.Required, len(v.Validators) > 0
		case ds.Int64Attribute:
			required, ready = v.Required, len(v.Validators) > 0
		case rs.StringAttribute:
			required, ready = v.Required, len(v.Validators) > 0
		case rs.Int64Attribute:
			required, ready = v.Required, len(v.Validators) > 0
		}
		if required && !ready && (key == "organization" || key == "id" || strings.HasSuffix(key, "_id") || key == "credential" || key == "recipe" || key == "role") {
			t.Errorf("%s.%s lacks a path validator", name, key)
		}
	}
	for _, newSource := range provider.DataSources(ctx) {
		d := newSource()
		var meta datasource.MetadataResponse
		var schema datasource.SchemaResponse
		d.Metadata(ctx, datasource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		d.Schema(ctx, datasource.SchemaRequest{}, &schema)
		orgCheck(t, schema.Diagnostics)
		for key, attr := range schema.Schema.Attributes {
			check("data."+meta.TypeName, key, attr)
		}
	}
	for _, newResource := range provider.Resources(ctx) {
		r := newResource()
		var meta resource.MetadataResponse
		var schema resource.SchemaResponse
		r.Metadata(ctx, resource.MetadataRequest{ProviderTypeName: "laravelforge"}, &meta)
		r.Schema(ctx, resource.SchemaRequest{}, &schema)
		orgCheck(t, schema.Diagnostics)
		for key, attr := range schema.Schema.Attributes {
			check(meta.TypeName, key, attr)
		}
	}
}

func TestPathProtocolValidation(t *testing.T) {
	protocol, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, config string
		valid        bool
	}{
		{"database", `{"organization":"a/b","server_id":2,"id":1}`, false},
		{"database", `{"organization":"a\\b","server_id":2,"id":1}`, false},
		{"database", `{"organization":"ops\u001fteam","server_id":2,"id":1}`, false},
		{"database", `{"organization":"..","server_id":2,"id":1}`, false},
		{"database", `{"organization":"ops ","server_id":2,"id":1}`, false},
		{"database", `{"organization":"a?b#c","server_id":2,"id":1}`, true},
		{"server", `{"organization":"ops","id":0}`, false},
		{"site", `{"organization":"ops","id":-3}`, false},
		{"server_event", `{"organization":"ops","server_id":1,"id":"0"}`, false},
		{"org_role", `{"organization":"ops","id":"+1"}`, false},
		{"provider_size", `{"provider_id":1,"id":"."}`, false},
		{"provider_region_size", `{"provider_id":1,"region_id":2,"id":"a/b"}`, false},
		{"provider_region_size", `{"provider_id":1,"region_id":2,"id":"a b?c"}`, true},
		{"server_log", `{"organization":"ops","server_id":2,"key":".."}`, false},
		{"site_npm_credential", `{"organization":"ops","server_id":2,"site_id":3,"registry":"https://registry.test/scope/"}`, true},
		{"site_composer_credential", `{"organization":"ops","server_id":2,"site_id":3,"repository":".."}`, false},
		{"server_events", `{"organization":"ops","server_id":-2}`, false},
	} {
		resp, err := protocol.ValidateDataResourceConfig(t.Context(), &tfprotov6.ValidateDataResourceConfigRequest{TypeName: "laravelforge_" + test.name, Config: &tfprotov6.DynamicValue{JSON: []byte(test.config)}})
		if err != nil {
			t.Fatal(err)
		}
		valid := true
		for _, d := range resp.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityError {
				if !strings.Contains(d.Summary, "Invalid Forge") && !strings.Contains(d.Summary, "Invalid collection") {
					t.Errorf("%s rejected for unexpected reason: %s (%s)", test.name, d.Summary, d.Detail)
				}
				valid = false
			}
		}
		if valid != test.valid {
			t.Errorf("validation %v for %s %s, expected %v", valid, test.name, test.config, test.valid)
		}
	}
}

func TestPathEscapingAndItemIdentity(t *testing.T) {
	c := orgMock(t,
		orgExchange{"GET /api/orgs/test%3Fa%23b%25%20c/servers/3/database/schemas/4", "", 200, `{"data":{"id":"4","attributes":{"name":"app"}}}`},
		orgExchange{"GET /api/providers/3/regions/7/sizes/a%20b%3F%23%25", "", 200, `{"data":{"id":"a b?#%","attributes":{"name":"small"}}}`},
		orgExchange{"GET /api/orgs/test%3Fa/servers/3/php/versions", "", 200, `{"data":[{"id":"7","attributes":{"version":"8.6"}}]}`},
		orgExchange{"GET /api/orgs/test/servers/3/database/schemas/4", "", 200, `{"data":{"id":"8","attributes":{"name":"other"}}}`},
		orgExchange{"GET /api/providers/3/sizes/a", "", 200, `{"data":{"id":"b","attributes":{"name":"other"}}}`},
		orgExchange{"GET /api/predefined-roles/3", "", 200, `{"data":{"id":"4","attributes":{"name":"other"}}}`},
		orgExchange{"GET /api/orgs/test/servers/3/sites/2/npm/credentials/npm.test", "", 200, `{"data":{"id":"abc","attributes":{"registry":"other.test","token":"should-not-be-stored"}}}`},
	)
	db := databaseDataSourceModel{Organization: types.StringValue("test?a#b% c"), ServerID: types.Int64Value(3), ID: types.Int64Value(4)}
	orgData(t, &databaseDataSource{client: c}, &db)
	if db.Name.ValueString() != "app" {
		t.Fatal("database name missing")
	}
	size := providerRegionSizeDataSourceModel{ProviderID: types.Int64Value(3), RegionID: types.Int64Value(7), ID: types.StringValue("a b?#%")}
	orgData(t, &providerRegionSizeDataSource{client: c}, &size)
	if size.Name.ValueString() != "small" {
		t.Fatal("size name missing")
	}
	if endpoint, err := serverPHPFPMPath(t.Context(), c, "test?a", 3, "php86"); err != nil || endpoint != "/api/orgs/test%3Fa/servers/3/php/versions/7/configs/fpm" {
		t.Fatalf("incorrect FPM path %s: %v", endpoint, err)
	}
	for _, test := range []struct {
		source datasource.DataSource
		config string
	}{
		{&databaseDataSource{client: c}, `{"organization":"test","server_id":3,"id":4}`},
		{&providerSizeDataSource{client: c}, `{"provider_id":3,"id":"a"}`},
		{&predefinedRoleDataSource{client: c}, `{"id":3}`},
		{&siteNpmCredentialDataSource{client: c}, `{"organization":"test","server_id":3,"site_id":2,"registry":"npm.test"}`},
	} {
		ctx := t.Context()
		var schema datasource.SchemaResponse
		test.source.Schema(ctx, datasource.SchemaRequest{}, &schema)
		orgCheck(t, schema.Diagnostics)
		raw, err := tftypes.ValueFromJSONWithOpts([]byte(test.config), schema.Schema.Type().TerraformType(ctx), tftypes.ValueFromJSONOpts{})
		if err != nil {
			t.Fatal(err)
		}
		resp := datasource.ReadResponse{State: tfsdk.State{Schema: schema.Schema}}
		test.source.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Raw: raw, Schema: schema.Schema}}, &resp)
		if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
			t.Errorf("accepted wrong identity for %T", test.source)
		}
	}
}
