package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestScheduledJobScopes(t *testing.T) {
	for _, tc := range []struct {
		scope, site, endpoint, importID string
		r                               resource.Resource
		d                               datasource.DataSource
	}{
		{"server", "", "/api/orgs/test/servers/3/scheduled-jobs", "test/3/8", NewScheduledJobResource(), NewScheduledJobDataSource()},
		{"site", `,"site_id":9`, "/api/orgs/test/servers/3/sites/9/scheduled-jobs", "test/3/9/8", NewSiteScheduledJobResource(), NewSiteScheduledJobDataSource()},
	} {
		t.Run(tc.scope, func(t *testing.T) {
			const attrs = `"name":"daily","command":"run","user":"forge","frequency":"custom","cron":"0 1 * * *"`
			const response = `{"data":{"type":"scheduledJobs","id":"8","attributes":{"name":"daily","command":"run","user":"forge","frequency":"Custom","cron":"0 1 * * *","status":"installed","created_at":null,"updated_at":null,"next_run_time":null}}}`
			const opts = `,"heartbeat":true,"grace_period":10`
			item := tc.endpoint + "/8"
			get := serverAPIStep{"GET " + item, "", 200, response}
			c := serverMockClient(t,
				serverAPIStep{"POST " + tc.endpoint, "{" + attrs + opts + "}", 202, `{"data":{"id":"8","type":"scheduledJobs"}}`},
				serverAPIStep{"GET " + item, "", 404, ""}, get, get, get,
				serverAPIStep{"GET " + item, "", 200, strings.Replace(strings.Replace(response, "Custom", "Weekly", 1), `"run"`, `"new-command"`, 1)},
				serverAPIStep{"DELETE " + item, "", 202, ""},
				serverAPIStep{"GET " + item, "", 404, ""},
				serverAPIStep{"GET " + item, "", 404, ""},
			)
			processResourceClient(t, tc.r, c)
			plan := `{"organization":"test","server_id":3` + tc.site + "," + attrs + opts + "}"
			checkServerDiags(t, processValidate(t, tc.r, plan))
			created := serverCreate(t, tc.r, plan)
			checkServerDiags(t, created.Diagnostics)
			checkProcessState(t, created.State, map[string]attr.Value{"id": types.Int64Value(8), "frequency": types.StringValue("custom"), "grace_period": types.Int64Value(10), "heartbeat": types.BoolValue(true), "next_run_time": types.StringNull(), "created_at": types.StringNull(), "updated_at": types.StringNull()})
			imported := serverImport(t, tc.r.(resource.ResourceWithImportState), tc.importID+"/true/10")
			if !created.State.Raw.Equal(imported.Raw) {
				t.Error("import failed to restore complete scheduled job state")
			}
			data := configuredDataRead(t, tc.d, c, `{"organization":"test","server_id":3,"id":8`+tc.site+"}")
			checkProcessState(t, data, map[string]attr.Value{"frequency": types.StringValue("Custom"), "cron": types.StringValue("0 1 * * *"), "name": types.StringValue("daily"), "updated_at": types.StringNull()})
			refreshed := processRefresh(t, tc.r, imported)
			checkProcessState(t, refreshed, map[string]attr.Value{"frequency": types.StringValue("weekly"), "command": types.StringValue("new-command"), "heartbeat": types.BoolValue(true)})
			processDelete(t, tc.r, refreshed)
			if !processRefresh(t, tc.r, refreshed).Raw.IsNull() {
				t.Fatal("missing scheduled job retained in state")
			}
		})
	}
}

func TestScheduledJobPresetAndExplicitFalse(t *testing.T) {
	const path = "/api/orgs/test/servers/3/scheduled-jobs"
	c := serverMockClient(t,
		serverAPIStep{"POST " + path, `{"command":"run","user":"root","frequency":"hourly","heartbeat":false}`, 202, `{"data":{"id":"8"}}`},
		serverAPIStep{"GET " + path + "/8", "", 200, `{"data":{"id":"8","attributes":{"command":"run","user":"root","frequency":"Hourly","cron":"0 * * * *","status":"installed"}}}`},
	)
	r := NewScheduledJobResource()
	processResourceClient(t, r, c)
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"command":"run","user":"root","frequency":"hourly","heartbeat":false}`)
	checkServerDiags(t, created.Diagnostics)
	checkProcessState(t, created.State, map[string]attr.Value{"heartbeat": types.BoolValue(false), "frequency": types.StringValue("hourly"), "cron": types.StringValue("0 * * * *"), "grace_period": types.Int64Null()})
}

func TestScheduledJobOutputsAndProcessLogs(t *testing.T) {
	for _, tc := range []struct {
		name               string
		d                  datasource.DataSource
		extra, path, field string
	}{
		{"server job", NewScheduledJobOutputDataSource(), `"scheduled_job_id":12`, "scheduled-jobs/12/output", "output"},
		{"site job", NewSiteScheduledJobOutputDataSource(), `"site_id":9,"scheduled_job_id":12`, "sites/9/scheduled-jobs/12/output", "output"},
		{"process", NewServerBackgroundProcessLogDataSource(), `"background_process_id":12`, "background-processes/12/log", "content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, content := range []string{"private\nline two", ""} {
				item := "GET /api/orgs/test/servers/3/" + tc.path
				c := serverMockClient(t,
					serverAPIStep{item, "", 200, fmt.Sprintf(`{"data":{"id":"log","attributes":{%q:%q}}}`, tc.field, content)},
					serverAPIStep{item, "", 200, `{"data":{"id":"log","attributes":{}}}`},
				)
				data := configuredDataRead(t, tc.d, c, `{"organization":"test","server_id":3,`+tc.extra+"}")
				checkProcessState(t, data, map[string]attr.Value{tc.field: types.StringValue(content)})
				if !data.Schema.GetAttributes()[tc.field].IsSensitive() {
					t.Error("content is not sensitive")
				}
				// Missing content is not a successful read of an empty file.
				resp := datasource.ReadResponse{State: data}
				tc.d.Read(t.Context(), datasource.ReadRequest{Config: tfsdk.Config(data)}, &resp)
				if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(data.Raw) {
					t.Error("missing content should report an error and preserve state")
				}
			}
		})
	}
}

func TestScheduledJobInvalidConfiguration(t *testing.T) {
	for _, r := range []resource.Resource{NewScheduledJobResource(), NewSiteScheduledJobResource()} {
		for _, cfg := range []string{
			`{"frequency":"custom"}`, `{"frequency":"custom","cron":"  "}`, `{"frequency":"daily"}`,
			`{"frequency":"minutely","heartbeat":false,"grace_period":2}`, `{"frequency":"nightly","heartbeat":true,"grace_period":3}`,
		} {
			if !processValidate(t, r, cfg).HasError() {
				t.Errorf("accepted invalid job %s", cfg)
			}
		}
	}
}

func TestScheduledJobImportValidation(t *testing.T) {
	for _, tc := range []struct {
		r       resource.Resource
		invalid []string
	}{
		{NewScheduledJobResource(), []string{"test/2/0", "/2/7", "test/2/9/7", "test/2/7/false/2", "test/2/7/true/0", "test/2/7/true/1/1"}},
		{NewSiteScheduledJobResource(), []string{"test/2/7", "test/0/7/3", "test/2/no/3", "test/2/7/-1"}},
		{NewServerBackgroundProcessResource(), []string{"test/2", "/2/7", "test/2/0", "test/-2/7"}},
		{NewSiteHeartbeatResource(), []string{"test/3/55", "test/3/-1/55", "test/3/7/0"}},
		{NewSiteHorizonResource(), []string{"test/3/7/8", "../3/7", "test/0/8"}},
		{NewSiteOctaneResource(), []string{"test/3/7/other"}},
		{NewSiteLaravelMaintenanceResource(), []string{"test/3/7/404"}},
	} {
		p := serverPlan(t, tc.r, "null")
		for _, id := range tc.invalid {
			resp := resource.ImportStateResponse{State: tfsdk.State(p)}
			tc.r.(resource.ResourceWithImportState).ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &resp)
			if !resp.Diagnostics.HasError() {
				t.Errorf("%T accepted invalid import ID %q", tc.r, id)
			}
		}
	}
}

func TestScheduledJobIncompleteReadKeepsState(t *testing.T) {
	const base = "/api/orgs/test/servers/3/"
	const input = `{"organization":"test","server_id":3,"id":2,"command":"run","user":"forge"`
	for _, tc := range []struct {
		kind           string
		r              resource.Resource
		path, previous string
	}{
		{"job", NewScheduledJobResource(), "scheduled-jobs/2", input + `,"frequency":"nightly"}`},
		{"process", NewServerBackgroundProcessResource(), "background-processes/2", input + `,"name":"run","processes":1}`},
		{"heartbeat", NewSiteHeartbeatResource(), "sites/9/heartbeats/2", `{"organization":"test","server_id":3,"site_id":9,"id":2,"frequency":1,"grace_period":1,"name":"test"}`},
	} {
		t.Run(tc.kind, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"GET " + base + tc.path, "", 200, `{"data":{"id":"2","attributes":{}}}`},
				serverAPIStep{"GET " + base + tc.path, "", 200, `{"data":{"id":"33","attributes":{"command":"other","processes":1,"frequency":1,"name":"other","grace_period":5,"user":"forge","status":"running"}}}`},
				serverAPIStep{"GET " + base + tc.path, "", 403, `{"message":"sensitive-detail"}`},
			)
			processResourceClient(t, tc.r, c)
			p := serverPlan(t, tc.r, tc.previous)
			state := tfsdk.State(p)
			for range 3 {
				resp := resource.ReadResponse{State: state}
				tc.r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
				if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "sensitive-detail") {
					t.Error("an invalid or rejected read must preserve state and report a safe diagnostic")
				}
			}
		})
	}
}
