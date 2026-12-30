package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteLaravelIntegrations(t *testing.T) {
	const parents = `{"organization":"test","server_id":3,"site_id":9`
	const process = `,"relationships":{"backgroundProcess":{"data":{"type":"backgroundProcesses","id":"42"}}}`
	const job = `,"relationships":{"job":{"data":{"type":"scheduledJobs","id":"17"}}}`
	const missing = `,"relationships":{"backgroundProcess":{"data":null}}`
	type test struct {
		slug                                   string
		r                                      resource.Resource
		d                                      datasource.DataSource
		extra, body, attrs, link, importSuffix string
		check                                  map[string]attr.Value
	}
	for _, tc := range []test{
		{
			slug: "horizon", r: NewSiteHorizonResource(), d: NewSiteHorizonDataSource(),
			attrs: `{"enabled":"true","horizon_installed":true}`, link: process,
			check: map[string]attr.Value{"enabled": types.StringValue("true"), "background_process_id": types.Int64Value(42), "horizon_installed": types.BoolValue(true)},
		}, {
			slug: "pulse", r: NewSitePulseResource(), d: NewSitePulseDataSource(),
			attrs: `{"enabled":true,"pulse_installed":true}`, link: missing,
			check: map[string]attr.Value{"enabled": types.StringValue("true"), "background_process_id": types.Int64Null(), "pulse_installed": types.BoolValue(true)},
		}, {
			slug: "inertia", r: NewSiteInertiaResource(), d: NewSiteInertiaDataSource(),
			attrs: `{"enabled":"1","inertia_installed":true}`, link: `,"relationships":{"backgroundProcess":{"links":{"related":"/processes/44"}}}`,
			check: map[string]attr.Value{"enabled": types.StringValue("1"), "background_process_id": types.Int64Value(44), "inertia_installed": types.BoolValue(true)},
		}, {
			slug: "laravel-scheduler", r: NewSiteLaravelSchedulerResource(), d: NewSiteLaravelSchedulerDataSource(),
			attrs: `{"enabled":true,"laravel_installed":true}`, link: job,
			check: map[string]attr.Value{"enabled": types.BoolValue(true), "scheduled_job_id": types.Int64Value(17), "laravel_installed": types.StringValue("true")},
		}, {
			slug: "laravel-maintenance", r: NewSiteLaravelMaintenanceResource(), d: NewSiteLaravelMaintenanceDataSource(),
			extra: `,"status_code":503`, body: `{"status":503}`, attrs: `{"enabled":true,"laravel_installed":true,"status":null}`, importSuffix: "/503",
			check: map[string]attr.Value{"enabled": types.BoolValue(true), "status": types.StringNull(), "laravel_installed": types.BoolValue(true)},
		}, {
			slug: "octane", r: NewSiteOctaneResource(), d: NewSiteOctaneDataSource(),
			extra: `,"server":"frankenphp","port":"8080"`, body: `{"server":"frankenphp","port":"8080"}`, attrs: `{"enabled":"true","octane_installed":true,"port":8080}`, link: process, importSuffix: "/frankenphp",
			check: map[string]attr.Value{"background_process_id": types.Int64Value(42), "octane_installed": types.BoolValue(true)},
		}, {
			slug: "reverb", r: NewSiteReverbResource(), d: NewSiteReverbDataSource(),
			extra: `,"port":"9000","host":"ws.test","connections":50000`, body: `{"port":"9000","host":"ws.test","connections":50000}`, attrs: `{"enabled":"true","reverb_installed":true,"port":9000,"host":"ws.test","connections":50000}`, link: process,
			check: map[string]attr.Value{"background_process_id": types.Int64Value(42), "reverb_installed": types.BoolValue(true), "host": types.StringValue("ws.test"), "connections": types.Int64Value(50000)},
		},
	} {
		t.Run(tc.slug, func(t *testing.T) {
			endpoint := "/api/orgs/test/servers/3/sites/9/integrations/" + tc.slug
			response := fmt.Sprintf(`{"data":{"type":"integrations","id":"9","attributes":%s%s},"included":[{"type":"backgroundProcesses","id":"44"}]}`, tc.attrs, tc.link)
			get := serverAPIStep{"GET " + endpoint, "", 200, response}
			disabled := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"9","attributes":{"enabled":"false","laravel_installed":true},"relationships":{"backgroundProcess":{"data":null},"job":{"data":null}}}}`}
			steps := []serverAPIStep{{"POST " + endpoint, tc.body, 202, ""}}
			if tc.slug == "laravel-maintenance" {
				steps = append(steps, serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"9","attributes":{"enabled":false,"status":"enabling","laravel_installed":true}}}`})
			}
			steps = append(steps, get, get, get, disabled, disabled)
			if tc.slug != "inertia" {
				steps = append(steps, serverAPIStep{"DELETE " + endpoint, "", 202, ""}, disabled)
			}
			c := serverMockClient(t, steps...)
			processResourceClient(t, tc.r, c)
			plan := parents + tc.extra + "}"
			checkServerDiags(t, processValidate(t, tc.r, plan))
			created := serverCreate(t, tc.r, plan)
			checkServerDiags(t, created.Diagnostics)
			checkProcessState(t, created.State, tc.check)
			imported := serverImport(t, tc.r.(resource.ResourceWithImportState), "test/3/9"+tc.importSuffix)
			if !imported.Raw.Equal(created.State.Raw) {
				t.Error("integration import did not restore enabled state")
			}
			data := configuredDataRead(t, tc.d, c, parents+"}")
			checkProcessState(t, data, tc.check)
			if tc.slug == "reverb" || tc.slug == "octane" {
				port := int64(9000)
				if tc.slug == "octane" {
					port = 8080
				}
				checkProcessState(t, imported, map[string]attr.Value{"port": types.StringValue(fmt.Sprint(port)), "installed_port": types.Int64Value(port)})
				checkProcessState(t, data, map[string]attr.Value{"port": types.Int64Value(port)})
			}
			if !processRefresh(t, tc.r, created.State).Raw.IsNull() {
				t.Fatal("disabled status must drop the managed resource")
			}
			data = configuredDataRead(t, tc.d, c, parents+"}")
			var flag attr.Value = types.StringValue("false")
			if strings.HasPrefix(tc.slug, "laravel-") {
				flag = types.BoolValue(false)
			}
			checkProcessState(t, data, map[string]attr.Value{"enabled": flag})
			diags := processDelete(t, tc.r, imported)
			if tc.slug == "inertia" && len(diags.Warnings()) == 0 {
				t.Error("missing warning for state-only Inertia removal")
			}
		})
	}
}

func TestSiteLaravelMaintenanceSecrets(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/9/integrations/laravel-maintenance"
	const attrs = `{"data":{"id":"9","attributes":{"enabled":true,"laravel_installed":true,"status":null}}}`
	const plan = `{"organization":"test","server_id":3,"site_id":9,"status_code":307,"redirect":"https://example.test/maintenance","secret_wo_version":1}`
	const body = `{"status":307,"redirect":"https://example.test/maintenance","secret":"bypass-value"}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + endpoint, body, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, attrs},
		serverAPIStep{"GET " + endpoint, "", 404, ""},
		serverAPIStep{"DELETE " + endpoint, "", 404, ""},
		serverAPIStep{"POST " + endpoint, body, 422, `{"message":"bypass-value"}`},
	)
	r := NewSiteLaravelMaintenanceResource()
	processResourceClient(t, r, c)
	config := strings.TrimSuffix(plan, "}") + `,"secret_wo":"bypass-value"}`
	checkServerDiags(t, processValidate(t, r, config))
	result := serverCreate(t, r, plan, config)
	checkServerDiags(t, result.Diagnostics)
	if strings.Contains(result.State.Raw.String(), "bypass-value") {
		t.Fatal("maintenance secret reached state")
	}
	attrsSchema := result.State.Schema.GetAttributes()
	if !attrsSchema["secret"].IsSensitive() || !attrsSchema["secret_wo"].IsSensitive() || !attrsSchema["secret_wo"].IsWriteOnly() {
		t.Error("maintenance secret schema is not protected")
	}
	if !processRefresh(t, r, result.State).Raw.IsNull() {
		t.Error("missing integration retained in state")
	}
	processDelete(t, r, result.State)
	rejected := serverCreate(t, r, plan, config)
	if !rejected.Diagnostics.HasError() || strings.Contains(rejected.Diagnostics.Errors()[0].Detail(), "bypass-value") {
		t.Error("expected a safe rejection")
	}
}

func TestSiteLaravelIntegrationFailure(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/9/integrations/horizon"
	c := serverMockClient(t,
		serverAPIStep{"POST " + endpoint, "", 202, ""},
		serverAPIStep{"GET " + endpoint, "", 403, `{"message":"private"}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"9","attributes":{"enabled":"true"},"relationships":{"backgroundProcess":{"data":{"id":"invalid","type":"backgroundProcesses"}}}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"id":"9","attributes":{"horizon_installed":true}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"enabled":false}}}`},
		serverAPIStep{"DELETE " + endpoint, "", 202, ""},
		serverAPIStep{"GET " + endpoint, "", 403, ""},
	)
	r := NewSiteHorizonResource()
	processResourceClient(t, r, c)
	result := serverCreate(t, r, `{"organization":"test","server_id":3,"site_id":9}`)
	if !result.Diagnostics.HasError() || strings.Contains(result.Diagnostics.Errors()[0].Detail(), "private") {
		t.Error("expected safe diagnostic after authorization error")
	}
	checkProcessState(t, result.State, map[string]attr.Value{"site_id": types.Int64Value(9), "enabled": types.StringNull()})
	for range 3 {
		resp := resource.ReadResponse{State: result.State}
		r.Read(t.Context(), resource.ReadRequest{State: result.State}, &resp)
		if !resp.Diagnostics.HasError() || resp.State.Raw.IsNull() {
			t.Error("invalid responses must fail without dropping the integration")
		}
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: result.State}, &deleted)
	if !deleted.Diagnostics.HasError() {
		t.Error("failed delete confirmation was ignored")
	}
}

func TestSiteLaravelIntegrationValidation(t *testing.T) {
	for _, tc := range []struct {
		r       resource.Resource
		invalid []string
	}{
		{NewSiteReverbResource(), []string{`{"connections":0}`, `{"connections":50001}`, `{"port":"100000"}`, `{"host":""}`}},
		{NewSiteOctaneResource(), []string{`{"port":"0"}`, `{"server":"other"}`}},
		{NewSiteLaravelMaintenanceResource(), []string{`{"status_code":200}`, `{"secret_wo":"private"}`, `{"secret_wo_version":1}`, `{"secret":"a","secret_wo":"b","secret_wo_version":1}`}},
		{NewServerBackgroundProcessResource(), []string{`{"user":"nobody"}`, `{"processes":0}`, `{"startsecs":-1}`, `{"stopwaitsecs":-1}`, `{"config_wo":"private"}`, `{"config":"private","config_wo":"x","config_wo_version":1}`}},
	} {
		for _, cfg := range tc.invalid {
			if !processValidate(t, tc.r, cfg).HasError() {
				t.Errorf("%T accepted invalid options", tc.r)
			}
		}
	}
}

func TestSiteOctaneStringPortAndRemoteDrift(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/9/integrations/octane"
	const attrs = `{"data":{"id":"9","attributes":{"enabled":"true","octane_installed":true,"port":8080}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + endpoint, `{"port":"08080","server":"swoole"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, attrs},
		serverAPIStep{"GET " + endpoint, "", 200, strings.Replace(attrs, "8080", "8081", 1)},
	)
	r := NewSiteOctaneResource()
	processResourceClient(t, r, c)
	const plan = `{"organization":"test","server_id":3,"site_id":9,"port":"08080","server":"swoole"}`
	checkServerDiags(t, processValidate(t, r, plan))
	result := serverCreate(t, r, plan)
	checkServerDiags(t, result.Diagnostics)
	checkProcessState(t, result.State, map[string]attr.Value{"port": types.StringValue("08080"), "installed_port": types.Int64Value(8080)})
	refreshed := processRefresh(t, r, result.State)
	checkProcessState(t, refreshed, map[string]attr.Value{"port": types.StringValue("8081"), "installed_port": types.Int64Value(8081)})
}
