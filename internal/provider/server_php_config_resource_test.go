package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestServerPHPCLIConfigLifecycle(t *testing.T) {
	const endpoint = serverPHPTestRoot + "versions/42/configs/cli"
	const config = `{"organization":"test","server_id":3,"php_version":42,"config":"memory_limit=300M\r\n"}`
	read := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":"memory_limit=300M\n"}}}`}
	c := serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"config":"memory_limit=300M\r\n"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":"memory_limit=128M\n"}}}`},
		read, read, read,
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":""}}}`},
		serverAPIStep{"PUT " + endpoint, `{"config":"memory_limit=512M"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":"memory_limit=512M\n"}}}`},
	)
	r := &serverPHPCLIConfigResource{client: c}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	checkServerPHPString(t, created.State, "config", "memory_limit=300M\r\n")
	checkServerPHPString(t, created.State, "configuration", "memory_limit=300M\n")
	imported := serverImport(t, r, "test/3/42")
	checkServerPHPString(t, imported, "config", "memory_limit=300M\n")
	checkServerPHPString(t, imported, "configuration", "memory_limit=300M\n")
	data := serverDataRead(t, &serverPHPCLIConfigDataSource{client: c}, `{"organization":"test","server_id":3,"php_version":42}`)
	checkServerPHPString(t, data, "configuration", "memory_limit=300M\n")
	refresh := resource.ReadResponse{State: created.State}
	r.Read(t.Context(), resource.ReadRequest{State: created.State}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	checkServerPHPString(t, refresh.State, "config", "")
	updated := serverUpdate(t, r, refresh.State, `{"organization":"test","server_id":3,"php_version":42,"config":"memory_limit=512M"}`)
	checkServerDiags(t, updated.Diagnostics)
	checkServerPHPString(t, updated.State, "config", "memory_limit=512M")
	checkServerPHPString(t, updated.State, "configuration", "memory_limit=512M\n")
}

func TestServerPHPFPMConfigInstallationLookup(t *testing.T) {
	const collection = serverPHPTestRoot + "versions"
	const endpoint = collection + "/42/configs/fpm"
	const config = `{"organization":"test","server_id":3,"php_version":"php86","configuration":"pm.max_children = 4"}`
	list := serverAPIStep{"GET " + collection, "", 200, `{"data":[{"id":"7","attributes":{"version":"8.5"}},` + serverPHPTestItem + `]}`}
	read := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":"pm.max_children = 4\n"}}}`}
	c := serverMockClient(t, list,
		serverAPIStep{"PUT " + endpoint, `{"config":"pm.max_children = 4"}`, 202, ""},
		read, read, list, read,
		serverAPIStep{"GET " + collection, "", 200, `{"data":[]}`},
	)
	r := &serverPHPFpmConfigResource{client: c}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	checkServerPHPString(t, created.State, "php_version", "php86")
	checkServerPHPString(t, created.State, "configuration", "pm.max_children = 4")
	imported := serverImport(t, r, "test/3/42")
	checkServerPHPString(t, imported, "php_version", "42")
	checkServerPHPString(t, imported, "configuration", "pm.max_children = 4\n")
	data := serverDataRead(t, &serverPHPFpmConfigDataSource{client: c}, `{"organization":"test","server_id":3,"php_version":"8.6"}`)
	checkServerPHPString(t, data, "configuration", "pm.max_children = 4\n")
	refresh := resource.ReadResponse{State: created.State}
	r.Read(t.Context(), resource.ReadRequest{State: created.State}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	if !refresh.State.Raw.IsNull() {
		t.Fatal("missing installation did not remove the FPM configuration")
	}
}

func TestServerPHPFPMConfigRejectsAmbiguousVersion(t *testing.T) {
	const collection = serverPHPTestRoot + "versions"
	c := serverMockClient(t,
		serverAPIStep{"GET " + collection, "", 200, `{"data":[{"id":"7","attributes":{"version":"8.6"}},` + serverPHPTestItem + `]}`},
	)
	r := &serverPHPFpmConfigResource{client: c}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"php_version":"php86","configuration":"example"}`)
	if !created.Diagnostics.HasError() {
		t.Fatal("ambiguous PHP installation was accepted")
	}
}

func TestServerPHPPoolConfigScopedRead(t *testing.T) {
	const endpoint = serverPHPTestRoot + "versions/42/configs/pool"
	const config = `{"organization":"test","server_id":3,"php_version_id":42,"user":"app+site","config":"[app]"}`
	read := serverAPIStep{"GET " + endpoint + "?user=app%2Bsite", "", 200, `{"data":{"attributes":{"configuration":"[app]"}}}`}
	c := serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"config":"[app]","user":"app+site"}`, 202, ""},
		read, read, read,
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"configuration":"[forge]"}}}`},
	)
	r := &serverPhpPoolConfigResource{client: c}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	checkServerPHPString(t, created.State, "configuration", "[app]")
	imported := serverImport(t, r, "test/3/42/app+site")
	checkServerPHPString(t, imported, "config", "[app]")
	checkServerPHPString(t, imported, "user", "app+site")
	data := serverDataRead(t, &serverPhpPoolConfigDataSource{client: c}, `{"organization":"test","server_id":3,"php_version_id":42,"user":"app+site"}`)
	checkServerPHPString(t, data, "configuration", "[app]")
	defaultPool := serverImport(t, r, "test/3/42")
	checkServerPHPString(t, defaultPool, "config", "[forge]")
}

func TestServerPHPConfigSensitive(t *testing.T) {
	for _, r := range []resource.Resource{NewServerPhpCliConfigResource(), NewServerPHPFpmConfigResource(), NewServerPhpPoolConfigResource()} {
		var schema resource.SchemaResponse
		r.Schema(t.Context(), resource.SchemaRequest{}, &schema)
		checkServerDiags(t, schema.Diagnostics)
		for _, name := range []string{"config", "configuration"} {
			if field, ok := schema.Schema.Attributes[name]; ok && !field.IsSensitive() {
				t.Errorf("%T.%s must be sensitive", r, name)
			}
		}
	}
	for _, d := range []datasource.DataSource{NewServerPhpCliConfigDataSource(), NewServerPHPFpmConfigDataSource(), NewServerPhpPoolConfigDataSource()} {
		var schema datasource.SchemaResponse
		d.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
		checkServerDiags(t, schema.Diagnostics)
		if !schema.Schema.Attributes["configuration"].IsSensitive() {
			t.Errorf("%T.configuration must be sensitive", d)
		}
	}
	const endpoint = serverPHPTestRoot + "versions/42/configs/cli"
	c := serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"config":"sensitive-example"}`, 422, `{"message":"sensitive-example"}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{}}}`},
	)
	r := &serverPHPCLIConfigResource{client: c}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"php_version":42,"config":"sensitive-example"}`)
	if !created.Diagnostics.HasError() || strings.Contains(created.Diagnostics[0].Detail(), "sensitive-example") {
		t.Fatal("unsafe or missing PHP configuration diagnostics")
	}
	if _, err := readServerPHPConfiguration(t.Context(), c, endpoint, types.StringNull()); err == nil {
		t.Fatal("missing configuration was interpreted as empty")
	}
}
