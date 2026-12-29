package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func processResourceClient(t *testing.T, r resource.Resource, c *client.Client) {
	t.Helper()
	var resp resource.ConfigureResponse
	r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: c}, &resp)
	checkServerDiags(t, resp.Diagnostics)
}

func checkProcessState(t *testing.T, state tfsdk.State, expected map[string]attr.Value) {
	t.Helper()
	var obj types.Object
	checkServerDiags(t, state.Get(t.Context(), &obj))
	values := obj.Attributes()
	for key, want := range expected {
		if got, ok := values[key]; !ok || !want.Equal(got) {
			t.Errorf("unexpected state for %s", key)
		}
	}
}

func processRefresh(t *testing.T, r resource.Resource, state tfsdk.State) tfsdk.State {
	t.Helper()
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	return resp.State
}

func processDelete(t *testing.T, r resource.Resource, state tfsdk.State) diag.Diagnostics {
	t.Helper()
	var resp resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: state}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	return resp.Diagnostics
}

func processValidate(t *testing.T, r resource.Resource, input string) diag.Diagnostics {
	t.Helper()
	var resp resource.ValidateConfigResponse
	r.(resource.ResourceWithValidateConfig).ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, input)}, &resp)
	return resp.Diagnostics
}

func TestServerBackgroundProcessLifecycle(t *testing.T) {
	const base = "/api/orgs/test/servers/3/background-processes"
	const item = base + "/7"
	const plan = `{"organization":"test","server_id":3,"name":"queue","command":"php artisan queue:work","user":"forge","processes":3,"directory":"/app","site_id":2,"startsecs":0,"stopwaitsecs":30,"stopsignal":"SIGTERM","config_wo_version":1}`
	const post = `{"name":"queue","command":"php artisan queue:work","user":"forge","processes":3,"directory":"/app","site_id":2,"startsecs":0,"stopwaitsecs":30,"stopsignal":"SIGTERM"}`
	const running = `{"data":{"type":"backgroundProcesses","id":"7","attributes":{"command":"php artisan queue:work","user":"forge","processes":3,"directory":"/app","status":"running","created_at":"2026-10-01"}}}`
	get := serverAPIStep{"GET " + item, "", 200, running}
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, post, 202, `{"data":{"id":"7","type":"backgroundProcesses"}}`},
		serverAPIStep{"GET " + item, "", 200, strings.Replace(running, "running", "installing", 1)}, get,
		serverAPIStep{"PUT " + item, `{"name":"queue","config":"private-1"}`, 202, ""}, get,
		serverAPIStep{"PUT " + item, `{"name":"renamed"}`, 202, ""}, get,
		serverAPIStep{"PUT " + item, `{"name":"renamed","config":"private-2"}`, 202, ""}, get,
		get, get,
		serverAPIStep{"DELETE " + item, "", 202, ""},
		serverAPIStep{"GET " + item, "", 404, ""},
		serverAPIStep{"DELETE " + item, "", 404, ""},
		serverAPIStep{"GET " + item, "", 404, ""},
	)
	r := NewServerBackgroundProcessResource()
	processResourceClient(t, r, c)
	config := strings.TrimSuffix(plan, "}") + `,"config_wo":"private-1"}`
	checkServerDiags(t, processValidate(t, r, config))
	created := serverCreate(t, r, plan, config)
	checkServerDiags(t, created.Diagnostics)
	checkProcessState(t, created.State, map[string]attr.Value{
		"id": types.Int64Value(7), "type": types.StringValue("backgroundProcesses"), "status": types.StringValue("running"), "config_wo": types.StringNull(), "site_id": types.Int64Value(2),
	})
	renamed := strings.Replace(plan, `"queue"`, `"renamed"`, 1)
	renamed = strings.TrimSuffix(renamed, "}") + `,"id":7}`
	updated := serverUpdate(t, r, created.State, renamed, strings.Replace(config, `"queue"`, `"renamed"`, 1))
	checkServerDiags(t, updated.Diagnostics)
	rotated := strings.Replace(renamed, `"config_wo_version":1`, `"config_wo_version":2`, 1)
	changed := serverUpdate(t, r, updated.State, rotated, strings.TrimSuffix(rotated, "}")+`,"config_wo":"private-2"}`)
	checkServerDiags(t, changed.Diagnostics)
	refreshed := processRefresh(t, r, changed.State)
	if strings.Contains(refreshed.Raw.String()+created.State.Raw.String(), "private-") {
		t.Fatal("write-only Supervisor configuration reached state")
	}
	checkProcessState(t, refreshed, map[string]attr.Value{"name": types.StringValue("renamed"), "config_wo_version": types.Int64Value(2), "startsecs": types.Int64Value(0), "stopsignal": types.StringValue("SIGTERM")})
	imported := serverImport(t, r.(resource.ResourceWithImportState), "test/3/7")
	checkProcessState(t, imported, map[string]attr.Value{"command": types.StringValue("php artisan queue:work"), "processes": types.Int64Value(3), "name": types.StringNull(), "config": types.StringNull()})
	var modify resource.ModifyPlanResponse
	r.(resource.ResourceWithModifyPlan).ModifyPlan(t.Context(), resource.ModifyPlanRequest{State: refreshed, Plan: serverPlan(t, r, strings.Replace(rotated, `"config_wo_version":2`, `"config_wo_version":null`, 1))}, &modify)
	checkServerDiags(t, modify.Diagnostics)
	if len(modify.RequiresReplace) != 1 {
		t.Error("removing custom Supervisor configuration should regenerate the template")
	}
	processDelete(t, r, refreshed)
	processDelete(t, r, refreshed)
	if !processRefresh(t, r, refreshed).Raw.IsNull() {
		t.Fatal("missing process retained in state")
	}
}

func TestServerBackgroundProcessAliases(t *testing.T) {
	const base = "/api/orgs/test/servers/3/background-processes"
	const response = `{"data":{"type":"backgroundProcesses","id":"8","attributes":{"command":"work","user":"forge","processes":1,"directory":null,"status":"running"}}}`
	for _, tc := range []struct {
		kind        string
		r           resource.Resource
		d           datasource.DataSource
		extra, name string
	}{
		{"daemon", NewDaemonResource(), NewDaemonDataSource(), "", "Terraform daemon"},
		{"worker", NewWorkerResource(), NewWorkerDataSource(), `,"name":"queue","processes":1`, "queue"},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			var rs resource.SchemaResponse
			tc.r.Schema(t.Context(), resource.SchemaRequest{}, &rs)
			var ds datasource.SchemaResponse
			tc.d.Schema(t.Context(), datasource.SchemaRequest{}, &ds)
			if !strings.Contains(rs.Schema.DeprecationMessage, "laravelforge_server_background_process") || !strings.Contains(ds.Schema.DeprecationMessage, "laravelforge_server_background_process") {
				t.Fatal("missing migration guidance")
			}
			get := serverAPIStep{"GET " + base + "/8", "", 200, response}
			c := serverMockClient(t, serverAPIStep{"POST " + base, fmt.Sprintf(`{"command":"work","user":"forge","processes":1,"name":%q}`, tc.name), 202, response}, get, get)
			processResourceClient(t, tc.r, c)
			created := serverCreate(t, tc.r, `{"organization":"test","server_id":3,"command":"work","user":"forge"`+tc.extra+"}")
			checkServerDiags(t, created.Diagnostics)
			data := configuredDataRead(t, tc.d, c, `{"organization":"test","server_id":3,"id":8}`)
			for _, state := range []tfsdk.State{created.State, data} {
				checkProcessState(t, state, map[string]attr.Value{"id": types.Int64Value(8), "directory": types.StringNull(), "processes": types.Int64Value(1)})
			}
		})
	}
}

// Exercise the protocol with raw pre-migration states. The old schemas do not
// contain the new type, config and write-only fields.
func TestServerBackgroundProcessMoveState(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	const provider = "registry.opentofu.org/kirchdev/laravelforge"
	const common = `{"organization":"test","server_id":3,"id":7,"command":"work","user":"forge","processes":3,"directory":"/app","status":"running","created_at":"2026-10-01"`
	for _, tc := range []struct {
		kind, address, extra string
		version              int64
		match                bool
	}{
		{"daemon", provider, "", 0, true},
		{"worker", "registry.terraform.io/kirchdev/laravelforge", `,"name":"queue","site_id":9,"startsecs":0,"stopwaitsecs":30,"stopsignal":"SIGINT"`, 0, true},
		{"daemon", "registry.terraform.io/other/laravelforge", "", 0, false},
		{"worker", provider, "", 1, false},
		{"site", provider, "", 0, false},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			res, err := server.MoveResourceState(t.Context(), &tfprotov6.MoveResourceStateRequest{
				SourceProviderAddress: tc.address, SourceSchemaVersion: tc.version, SourceTypeName: "laravelforge_" + tc.kind,
				SourceState: &tfprotov6.RawState{JSON: []byte(common + tc.extra + "}")}, TargetTypeName: "laravelforge_server_background_process",
			})
			if err != nil {
				t.Fatal(err)
			}
			if !tc.match {
				if res.TargetState != nil || len(res.Diagnostics) == 0 {
					t.Fatal("unexpected migration of unrelated state")
				}
				return
			}
			for _, d := range res.Diagnostics {
				if d.Severity == tfprotov6.DiagnosticSeverityError {
					t.Fatalf("move failed: %s %s", d.Summary, d.Detail)
				}
			}
			if res.TargetState == nil {
				t.Fatal("missing moved state")
			}
			p := serverPlan(t, NewServerBackgroundProcessResource(), "null")
			raw, err := res.TargetState.Unmarshal(p.Schema.Type().TerraformType(t.Context()))
			if err != nil {
				t.Fatal(err)
			}
			expected := map[string]attr.Value{"id": types.Int64Value(7), "processes": types.Int64Value(3), "directory": types.StringValue("/app"), "config_wo": types.StringNull(), "type": types.StringValue("backgroundProcesses")}
			if tc.kind == "worker" {
				expected["name"] = types.StringValue("queue")
				expected["site_id"] = types.Int64Value(9)
				expected["stopsignal"] = types.StringValue("SIGINT")
			} else {
				expected["name"] = types.StringValue("Terraform daemon")
			}
			checkProcessState(t, tfsdk.State{Schema: p.Schema, Raw: raw}, expected)
		})
	}
}

func TestServerBackgroundProcessFailedConfigKeepsIdentity(t *testing.T) {
	const base = "/api/orgs/test/servers/3/background-processes"
	const response = `{"data":{"type":"backgroundProcesses","id":"8","attributes":{"command":"work","user":"forge","processes":1,"directory":null,"status":"running"}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, `{"name":"batch","command":"work","user":"forge","processes":1}`, 202, response},
		serverAPIStep{"GET " + base + "/8", "", 200, response},
		serverAPIStep{"PUT " + base + "/8", `{"name":"batch","config":"secret-content"}`, 422, `{"message":"secret-content"}`},
	)
	r := NewServerBackgroundProcessResource()
	processResourceClient(t, r, c)
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"name":"batch","command":"work","user":"forge","processes":1,"config":"secret-content"}`)
	if !created.Diagnostics.HasError() || strings.Contains(created.Diagnostics.Errors()[0].Detail(), "secret-content") {
		t.Fatal("expected a safe configuration error")
	}
	checkProcessState(t, created.State, map[string]attr.Value{"id": types.Int64Value(8), "config": types.StringNull()})
}

func TestServerBackgroundProcessStopped(t *testing.T) {
	// Forge restricts counts on creation. A read can report zero running workers.
	c := serverMockClient(t, serverAPIStep{"GET /api/orgs/test/servers/3/background-processes/7", "", 200, `{"data":{"type":"backgroundProcesses","id":"7","attributes":{"status":"stopped","processes":0,"user":"forge","command":"work","directory":null}}}`})
	data := configuredDataRead(t, NewServerBackgroundProcessDataSource(), c, `{"organization":"test","server_id":3,"id":7}`)
	checkProcessState(t, data, map[string]attr.Value{"processes": types.Int64Value(0), "status": types.StringValue("stopped")})
}
func TestBackgroundProcessRuntimeDriftAndErrors(t *testing.T) {
	const item = "/api/orgs/test/servers/3/background-processes/7"
	const plan = `{"organization":"test","server_id":3,"id":7,"name":"queue","command":"work\n","user":"forge","processes":3`
	const enabled = plan + `,"running":true}`
	get := func(status string, n int) serverAPIStep {
		return serverAPIStep{"GET " + item, "", 200, fmt.Sprintf(`{"data":{"type":"backgroundProcesses","id":"7","attributes":{"command":"work","user":"forge","processes":%d,"status":%q}}}`, n, status)}
	}
	start := serverAPIStep{"POST " + item + "/actions", `{"action":"start"}`, 202, ""}
	stopped, running := get("stopped", 0), get("running", 3)
	r := NewServerBackgroundProcessResource()
	processResourceClient(t, r, serverMockClient(t,
		stopped, stopped, start, stopped, running,
		serverAPIStep{"PUT " + item, `{"name":"renamed"}`, 202, ""}, stopped,
	))
	prior := tfsdk.State(serverPlan(t, r, enabled))
	drifted := processRefresh(t, r, prior)
	checkProcessState(t, drifted, map[string]attr.Value{"running": types.BoolValue(false), "processes": types.Int64Value(3), "command": types.StringValue("work\n")})
	started := serverUpdate(t, r, drifted, enabled)
	checkServerDiags(t, started.Diagnostics)
	checkProcessState(t, started.State, map[string]attr.Value{"running": types.BoolValue(true), "id": types.Int64Value(7)})
	renamed := serverUpdate(t, r, started.State, strings.Replace(plan, "queue", "renamed", 1)+"}")
	checkServerDiags(t, renamed.Diagnostics)
	checkProcessState(t, renamed.State, map[string]attr.Value{"running": types.BoolNull(), "status": types.StringValue("stopped")})

	for _, tc := range []struct {
		label string
		steps []serverAPIStep
	}{
		{"rejected", []serverAPIStep{stopped, {"POST " + item + "/actions", `{"action":"start"}`, 403, `{"message":"blocked"}`}}},
		{"fatal before action", []serverAPIStep{get("fatal", 0)}},
		{"fatal after action", []serverAPIStep{stopped, start, get("fatal", 0)}},
		{"unknown before action", []serverAPIStep{get("unknown", 0)}},
	} {
		t.Run(tc.label, func(t *testing.T) {
			resource := NewServerBackgroundProcessResource()
			processResourceClient(t, resource, serverMockClient(t, tc.steps...))
			failed := serverUpdate(t, resource, drifted, enabled)
			if !failed.Diagnostics.HasError() || !failed.State.Raw.Equal(drifted.Raw) {
				t.Fatal("failed process action reported as successful")
			}
		})
	}
}
