package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// Run the actual framework resource methods with a strict sequence of Forge
// requests, including empty 202 responses and subsequent reads.
type serverAPIStep struct {
	request  string
	body     string
	status   int
	response string
}

func serverMockClient(t *testing.T, steps ...serverAPIStep) *client.Client {
	t.Helper()
	var mu sync.Mutex
	index := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		got := req.Method + " " + req.URL.RequestURI()
		if index >= len(steps) {
			t.Errorf("unexpected request %s", got)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		step := steps[index]
		index++
		if got != step.request {
			t.Errorf("request %d = %s, expected %s", index, got, step.request)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			t.Error(err)
		}
		if step.body == "" {
			if len(raw) != 0 {
				t.Errorf("unexpected body for %s", got)
			}
		} else {
			var want, gotBody any
			if json.Unmarshal([]byte(step.body), &want) != nil || json.Unmarshal(raw, &gotBody) != nil || !reflect.DeepEqual(gotBody, want) {
				t.Errorf("incorrect request body for %s", got)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(step.status)
		if step.response != "" {
			_, _ = io.WriteString(w, step.response)
		}
	}))
	t.Cleanup(func() {
		srv.Close()
		if index != len(steps) {
			t.Errorf("received %d requests, expected %d", index, len(steps))
		}
	})
	return client.New(srv.URL, "mock")
}

func checkServerDiags(t *testing.T, diags diag.Diagnostics) {
	t.Helper()
	if diags.HasError() {
		t.Fatalf("framework diagnostics: %v", diags.Errors())
	}
}

func serverPlan(t *testing.T, r resource.Resource, input string) tfsdk.Plan {
	t.Helper()
	ctx := t.Context()
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	checkServerDiags(t, schema.Diagnostics)
	v, err := tftypes.ValueFromJSONWithOpts([]byte(input), schema.Schema.Type().TerraformType(ctx), tftypes.ValueFromJSONOpts{})
	if err != nil {
		t.Fatal(err)
	}
	return tfsdk.Plan{Schema: schema.Schema, Raw: v}
}

func serverConfig(t *testing.T, r resource.Resource, input string) tfsdk.Config {
	t.Helper()
	p := serverPlan(t, r, input)
	return tfsdk.Config(p)
}

func serverCreate(t *testing.T, r resource.Resource, plan string, config ...string) resource.CreateResponse {
	t.Helper()
	p := serverPlan(t, r, plan)
	cfg := plan
	if len(config) > 0 {
		cfg = config[0]
	}
	// Match the framework's typed null initial state. SetAttribute needs this
	// when creation succeeded but a follow-up read failed.
	resp := resource.CreateResponse{State: tfsdk.State{
		Schema: p.Schema,
		Raw:    tftypes.NewValue(p.Schema.Type().TerraformType(t.Context()), nil),
	}}
	r.Create(t.Context(), resource.CreateRequest{Plan: p, Config: serverConfig(t, r, cfg)}, &resp)
	return resp
}

func serverUpdate(t *testing.T, r resource.Resource, previous tfsdk.State, plan string, config ...string) resource.UpdateResponse {
	t.Helper()
	p := serverPlan(t, r, plan)
	cfg := plan
	if len(config) > 0 {
		cfg = config[0]
	}
	resp := resource.UpdateResponse{State: previous}
	r.Update(t.Context(), resource.UpdateRequest{State: previous, Plan: p, Config: serverConfig(t, r, cfg)}, &resp)
	return resp
}

func serverImport(t *testing.T, r resource.ResourceWithImportState, id string) tfsdk.State {
	t.Helper()
	p := serverPlan(t, r, "null")
	resp := resource.ImportStateResponse{State: tfsdk.State(p)}
	r.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	read := resource.ReadResponse{State: resp.State}
	r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &read)
	checkServerDiags(t, read.Diagnostics)
	return read.State
}

func configuredDataRead(t *testing.T, d datasource.DataSource, c *client.Client, config string) tfsdk.State {
	t.Helper()
	var resp datasource.ConfigureResponse
	d.(datasource.DataSourceWithConfigure).Configure(t.Context(), datasource.ConfigureRequest{ProviderData: c}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	return serverDataRead(t, d, config)
}

func serverDataRead(t *testing.T, d datasource.DataSource, config string) tfsdk.State {
	t.Helper()
	ctx := t.Context()
	var schema datasource.SchemaResponse
	d.Schema(ctx, datasource.SchemaRequest{}, &schema)
	checkServerDiags(t, schema.Diagnostics)
	v, err := tftypes.ValueFromJSONWithOpts([]byte(config), schema.Schema.Type().TerraformType(ctx), tftypes.ValueFromJSONOpts{})
	if err != nil {
		t.Fatal(err)
	}
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schema.Schema}}
	d.Read(ctx, datasource.ReadRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: v}}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	return resp.State
}

func TestDatabasePasswordLifecycle(t *testing.T) {
	const endpoint = "PUT /api/orgs/test/servers/3/database/password"
	r := &databasePasswordResource{client: serverMockClient(t,
		serverAPIStep{endpoint, `{"password":"secret-first"}`, 204, ""},
		serverAPIStep{endpoint, `{"password":"secret-second"}`, 204, ""},
		serverAPIStep{endpoint, `{"password":"secret-third"}`, 422, `{"message":"secret-third"}`},
	)}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"password_wo_version":1}`, `{"organization":"test","server_id":3,"password_wo_version":1,"password_wo":"secret-first"}`)
	checkServerDiags(t, created.Diagnostics)
	updated := serverUpdate(t, r, created.State, `{"organization":"test","server_id":3,"password_wo_version":2}`, `{"organization":"test","server_id":3,"password_wo_version":2,"password_wo":"secret-second"}`)
	checkServerDiags(t, updated.Diagnostics)
	if strings.Contains(created.State.Raw.String()+updated.State.Raw.String(), "secret") {
		t.Fatal("write-only password leaked into state")
	}
	imported := serverImport(t, r, "test/3/2")
	if !imported.Raw.Equal(updated.State.Raw) {
		t.Error("imported revision does not match the managed state")
	}
	unchanged := serverUpdate(t, r, imported, `{"organization":"test","server_id":3,"password_wo_version":2}`, `{"organization":"test","server_id":3,"password_wo_version":2,"password_wo":"do-not-replay"}`)
	checkServerDiags(t, unchanged.Diagnostics)
	if !unchanged.State.Raw.Equal(imported.Raw) {
		t.Fatal("an unchanged revision must not alter imported state")
	}
	failed := serverUpdate(t, r, updated.State, `{"organization":"test","server_id":3,"password_wo_version":3}`, `{"organization":"test","server_id":3,"password_wo_version":3,"password_wo":"secret-third"}`)
	if !failed.Diagnostics.HasError() || strings.Contains(failed.Diagnostics.Errors()[0].Detail(), "secret") {
		t.Fatal("expected a safe API error")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: updated.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestDatabaseBackupAssignments(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/schemas"
	const response = `{"data":{"id":"54","attributes":{"name":"app","status":"installed"}}}`
	r := &databaseResource{client: serverMockClient(t,
		serverAPIStep{"POST " + endpoint, `{"name":"app","user":"app_user","password":"one-time","backup_configuration_ids":[2,7]}`, 202, response},
		serverAPIStep{"GET " + endpoint + "/54", "", 200, response},
		serverAPIStep{"GET " + endpoint + "/54", "", 200, response},
	)}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"name":"app","user":"app_user","backup_configuration_ids":[2,7]}`, `{"organization":"test","server_id":3,"name":"app","user":"app_user","backup_configuration_ids":[2,7],"password_wo":"one-time"}`)
	checkServerDiags(t, created.Diagnostics)
	var m databaseResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 54 || !m.PasswordWO.IsNull() || len(m.BackupConfigurationIDs.Elements()) != 2 {
		t.Fatal("database state did not preserve the requested backup configuration IDs")
	}
	imported := serverImport(t, r, "test/3/54")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.BackupConfigurationIDs.IsNull() || !m.User.IsNull() {
		t.Fatal("import invented creation-only inputs")
	}
}

func TestDatabaseUserSelectiveUpdates(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/users"
	const response = `{"data":{"id":"8","attributes":{"name":"app","status":"installed"}}}`
	read := serverAPIStep{"GET " + endpoint + "/8", "", 200, response}
	r := &databaseUserResource{client: serverMockClient(t,
		serverAPIStep{"POST " + endpoint, `{"name":"app","password":"pw1","read_only":true,"database_ids":[2,3]}`, 202, response}, read,
		serverAPIStep{"PUT " + endpoint + "/8", `{"password":"pw2","database_ids":[2,3]}`, 202, ""}, read,
		serverAPIStep{"PUT " + endpoint + "/8", `{"database_ids":[]}`, 202, ""}, read,
		serverAPIStep{"PUT " + endpoint + "/8", `{"password":"pw3","database_ids":[]}`, 202, ""}, read,
		serverAPIStep{"PUT " + endpoint + "/8", `{"database_ids":[4]}`, 202, ""}, read,
		read, read,
	)}
	const config = `{"organization":"test","server_id":3,"name":"app","read_only":true,`
	const plan = config + `"id":8,`
	created := serverCreate(t, r, config+`"password":"pw1","database_ids":[2,3]}`)
	checkServerDiags(t, created.Diagnostics)
	first := serverUpdate(t, r, created.State, plan+`"password":"pw2","database_ids":[3,2]}`)
	checkServerDiags(t, first.Diagnostics)
	revoked := serverUpdate(t, r, first.State, plan+`"password":"pw2","database_ids":[]}`)
	checkServerDiags(t, revoked.Diagnostics)
	rotated := serverUpdate(t, r, revoked.State, plan+`"password_wo_version":1,"database_ids":[]}`, config+`"password_wo_version":1,"password_wo":"pw3","database_ids":[]}`)
	checkServerDiags(t, rotated.Diagnostics)
	grants := serverUpdate(t, r, rotated.State, plan+`"password_wo_version":1,"database_ids":[4]}`, config+`"password_wo_version":1,"password_wo":"never-send","database_ids":[4]}`)
	checkServerDiags(t, grants.Diagnostics)
	forgotten := serverUpdate(t, r, grants.State, plan+`"password_wo_version":1}`, config+`"password_wo_version":1,"password_wo":"never-send"}`)
	checkServerDiags(t, forgotten.Diagnostics)
	imported := serverImport(t, r, "test/3/8")
	var m databaseUserResourceModel
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.DatabaseIDs.IsNull() || !m.Password.IsNull() || !m.PasswordWO.IsNull() || !m.ReadOnly.IsNull() {
		t.Fatal("import invented database user settings")
	}
	for _, tc := range []struct {
		prior  tfsdk.State
		config string
	}{
		{imported, plan + `"password":"replacement"}`},
		{imported, plan + `"password_wo_version":2,"password_wo":"replacement"}`},
		{grants.State, strings.Replace(plan, "true", "false", 1) + `"database_ids":[4]}`},
	} {
		out := serverUpdate(t, r, tc.prior, tc.config)
		if !out.Diagnostics.HasError() || !out.State.Raw.Equal(tc.prior.Raw) {
			t.Fatal("unsafe change to an existing account was accepted")
		}
	}
}

func TestDatabaseAndServerInvalidImports(t *testing.T) {
	for _, test := range []struct {
		r       resource.ResourceWithImportState
		invalid []string
	}{
		{&databaseResource{}, []string{"test/3/0", "/3/4"}},
		{&databaseUserResource{}, []string{"test/0/4", "test/3/-1"}},
		{&databasePasswordResource{}, []string{"test/3", "test/3/0", "test/3/invalid"}},
		{&securityRuleResource{}, []string{"test/3/0/4", "test/3/4/-1"}},
		{&serverBackupConfigurationResource{}, []string{"test/3/0", "test/0/12"}},
		{&serverNetworkResource{}, []string{"test/0", "/3"}},
		{&firewallRuleResource{}, []string{"test/3/0", "/3/4"}},
		{&monitorResource{}, []string{"test/3/0", "test/3/4/5"}},
		{&serverSSHKeyResource{}, []string{"test/0/2", "test/3/-1"}},
		{&serverPHPVersionResource{}, []string{"test/3/0", "test/3/php86"}},
		{&serverPHPCLIConfigResource{}, []string{"test/0/2", "test/3/-1"}},
		{&serverPHPFpmConfigResource{}, []string{"test/3/0", "test/3/invalid"}},
		{&serverPhpPoolConfigResource{}, []string{"test/3/0", "test/3/4/", "test/3/4/a/b"}},
		{&serverPHPCLIVersionResource{}, []string{"test/0", "/3"}},
		{&serverPHPSiteVersionResource{}, []string{"test/-1", "test/3/4"}},
		{&serverPHPOpcacheResource{}, []string{"test/0", "/3"}},
		{NewServerPHPMaxExecutionTimeResource().(resource.ResourceWithImportState), []string{"test/0", "/3"}},
		{NewServerPhpMaxUploadSizeResource().(resource.ResourceWithImportState), []string{"test/-1", "test/3/extra"}},
	} {
		for _, id := range test.invalid {
			state := tfsdk.State(serverPlan(t, test.r, "null"))
			resp := resource.ImportStateResponse{State: state}
			test.r.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.IsNull() {
				t.Errorf("%T did not reject malformed import %q", test.r, id)
			}
		}
	}
}

func TestDatabaseAndServerAssignmentValidation(t *testing.T) {
	for _, test := range []struct {
		r     resource.ResourceWithValidateConfig
		input string
	}{
		{&databaseResource{}, `{"organization":"test","server_id":3,"name":"db","backup_configuration_ids":[0]}`},
		{&databaseUserResource{}, `{"organization":"test","server_id":3,"name":"app","database_ids":[-1]}`},
		{&serverNetworkResource{}, `{"organization":"test","server_id":3,"servers":[null]}`},
		{&databaseUserResource{}, `{"organization":"test","server_id":3,"name":"app","password_wo":"example","password_wo_version":0}`},
		{&databaseResource{}, `{"organization":"test","server_id":3,"name":"db","password_wo":"example"}`},
		{&databasePasswordResource{}, `{"organization":"test","server_id":3,"password_wo":"example","password_wo_version":-1}`},
		{&securityRuleResource{}, `{"organization":"test","server_id":3,"site_id":4,"name":""}`},
	} {
		var resp resource.ValidateConfigResponse
		test.r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, test.r, test.input)}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("%T accepted invalid configuration", test.r)
		}
	}
}
