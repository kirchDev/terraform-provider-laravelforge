package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestServerBackupPlanMembership(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/backups/12"
	const base = `{"organization":"test","server_id":3,"id":12,"storage_provider_id":6,"frequency":"daily","time":"12:00",`
	const desired = `"retention":8,"include_new_databases":%t,"database_ids":%s}`
	const prior = base + `"retention":7,"include_new_databases":%t,"database_ids":[2,4],"effective_database_ids":[2,4]}`
	const reply = `{"data":{"type":"backupConfigurations","id":"12","attributes":{"name":"nightly","directory":"db","bucket":"archive","notify_email":"ops@example.test","storage_provider_id":6,"schedule":"daily","time":"12:00","status":"installed","retention":%d,"include_new_databases":%t,"database_ids":%s}}}`
	const body = `{"name":"nightly","directory":"db","bucket":"archive","notification_email":"ops@example.test","storage_provider_id":6,"frequency":"daily","time":"12:00",` + desired
	for _, tc := range []struct {
		name, config, plan, fresh, sent string
		automatic                       bool
	}{
		{"ignored removal", "[2]", "[2,4]", "[2,4]", "[2,4]", false},
		{"index ignored", "[6,2]", "[6,4]", "[2,4]", "[6,4]", false},
		{"order retained", "[4,2]", "[4,2]", "[2,4]", "[4,2]", false},
		{"explicit removal", "[2]", "[2]", "[2,4]", "[2]", false},
		{"new automatic ID", "[2]", "[2,4]", "[4,2,9]", "[2,4,9]", true},
		{"remove only the planned ID", "[2]", "[2]", "[4,2,9]", "[2,9]", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverBackupConfigurationResource{client: serverMockClient(t,
				serverAPIStep{"GET " + endpoint, "", 200, fmt.Sprintf(reply, 7, tc.automatic, tc.fresh)},
				serverAPIStep{"PUT " + endpoint, fmt.Sprintf(body, tc.automatic, tc.sent), 202, ""},
				serverAPIStep{"GET " + endpoint, "", 200, fmt.Sprintf(reply, 8, tc.automatic, tc.sent)},
			)}
			state := tfsdk.State(serverPlan(t, r, fmt.Sprintf(prior, tc.automatic)))
			plan := fmt.Sprintf(base+desired, tc.automatic, tc.plan)
			config := fmt.Sprintf(base+desired, tc.automatic, tc.config)
			out := serverUpdate(t, r, state, plan, config)
			checkServerDiags(t, out.Diagnostics)
			var got, want, sent serverBackupConfigurationResourceModel
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &want))
			checkServerDiags(t, serverPlan(t, r, fmt.Sprintf(base+desired, tc.automatic, tc.sent)).Get(t.Context(), &sent))
			if !want.DatabaseIDs.Equal(got.DatabaseIDs) || !sent.DatabaseIDs.Equal(got.EffectiveDatabaseIDs) {
				t.Fatal("configured and effective membership must remain distinct")
			}
		})
	}
}

func TestServerBackupPlanSettings(t *testing.T) {
	const item = "/api/orgs/test/servers/3/database/backups/12"
	const attrs = `"storage_provider_id":6,"name":"nightly","time":"12:00","bucket":"archive","directory":"db","include_new_databases":true,"database_ids":[2,4]`
	const base = `{"organization":"test","server_id":3,"id":12,"frequency":"daily",`
	const prior = base + attrs + `,"effective_database_ids":[2,4],"retention":7}`
	const plan = base + attrs + `,"notification_email":"ops@example.test","retention":8}`
	const config = base + `"storage_provider_id":7,"name":"ignored","time":"13:30","bucket":"other","directory":"ignored","include_new_databases":false,"database_ids":[2],"notification_email":"","retention":8}`
	const fresh = `{"data":{"id":"12","attributes":{` + attrs + `,"schedule":"daily","notify_email":"ops@example.test","retention":7,"status":"installed"}}}`
	const body = `{"frequency":"daily",` + attrs + `,"notification_email":"ops@example.test","retention":8}`
	r := &serverBackupConfigurationResource{client: serverMockClient(t,
		serverAPIStep{"GET " + item, "", 200, fresh},
		serverAPIStep{"PUT " + item, body, 202, ""},
		serverAPIStep{"GET " + item, "", 200, strings.Replace(fresh, `"retention":7`, `"retention":8`, 1)},
	)}
	state := tfsdk.State(serverPlan(t, r, prior))
	out := serverUpdate(t, r, state, plan, config)
	checkServerDiags(t, out.Diagnostics)
}

func TestServerBackupPlanUnknownIDs(t *testing.T) {
	const raw = `{"organization":"test","server_id":3,"id":12,"storage_provider_id":6,"frequency":"daily","time":"12:00","database_ids":[2,4],"retention":7,"include_new_databases":false}`
	r := &serverBackupConfigurationResource{client: serverMockClient(t)}
	state := tfsdk.State(serverPlan(t, r, raw))
	plan := serverPlan(t, r, raw)
	checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("database_ids").AtListIndex(1), types.Int64Unknown()))
	out := resource.UpdateResponse{State: state}
	r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: plan, Config: serverConfig(t, r, raw)}, &out)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(state.Raw) {
		t.Fatal("an unresolved database ID must stop the update")
	}
}

func TestServerBackupPlanPreviouslyEmptyBucket(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/backups/12"
	const base = `{"organization":"test","server_id":3,"id":12,"storage_provider_id":6,"frequency":"daily","time":"12:00","database_ids":[2,4],"include_new_databases":true,`
	const prior = base + `"effective_database_ids":[2,4,7],"retention":7}`
	const config = base + `"bucket":"new","retention":8}`
	const attrs = `"storage_provider_id":6,"schedule":"daily","time":"12:00","name":"nightly","directory":"db","database_ids":[2,4,7,9],"include_new_databases":true,"status":"installed"`
	const reply = `{"data":{"id":"12","attributes":{` + attrs + `,"bucket":%s,"retention":%d}}}`
	const body = `{"storage_provider_id":6,"frequency":"daily","time":"12:00","name":"nightly","directory":"db","database_ids":[2,4,7,9],"include_new_databases":true,"retention":8`
	for _, tc := range []struct{ name, bucket, sent string }{
		{"ignored", "null", body + "}"},
		{"planned", `"new"`, body + `,"bucket":"new"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverBackupConfigurationResource{client: serverMockClient(t,
				serverAPIStep{"GET " + endpoint, "", 200, fmt.Sprintf(reply, "null", 7)},
				serverAPIStep{"PUT " + endpoint, tc.sent, 202, ""},
				serverAPIStep{"GET " + endpoint, "", 200, fmt.Sprintf(reply, tc.bucket, 8)},
			)}
			state := tfsdk.State(serverPlan(t, r, prior))
			plan := serverPlan(t, r, config)
			if tc.name == "ignored" {
				// Core replaced the ignored bucket with null. The framework then
				// marked this optional, computed value unknown during the update.
				checkServerDiags(t, plan.SetAttribute(t.Context(), path.Root("bucket"), types.StringUnknown()))
			}
			out := resource.UpdateResponse{State: state}
			r.Update(t.Context(), resource.UpdateRequest{State: state, Plan: plan, Config: serverConfig(t, r, config)}, &out)
			checkServerDiags(t, out.Diagnostics)
			var got serverBackupConfigurationResourceModel
			checkServerDiags(t, out.State.Get(t.Context(), &got))
			if got.Bucket.IsNull() != (tc.bucket == "null") || len(got.EffectiveDatabaseIDs.Elements()) != 4 || len(got.DatabaseIDs.Elements()) != 2 {
				t.Fatal("the planned destination or automatic assignments were lost")
			}
		})
	}
}

func TestServerBackupPlanMissingMembership(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/database/backups/12"
	const base = `{"organization":"test","server_id":3,"id":12,"storage_provider_id":6,"frequency":"hourly","include_new_databases":%t,`
	const read = `{"data":{"id":"12","attributes":{"storage_provider_id":6,"schedule":"hourly","retention":7,"include_new_databases":%t,"database_ids":[2,4,9],"status":"installed"}}}`
	for _, tc := range []struct {
		name, previous string
		automatic      bool
	}{
		{"incomplete import", "", false},
		{"incomplete automatic import", "", true},
		{"effective IDs missing", `"database_ids":[2,4],`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverBackupConfigurationResource{client: serverMockClient(t,
				serverAPIStep{"GET " + endpoint, "", 200, fmt.Sprintf(read, tc.automatic)},
			)}
			start := fmt.Sprintf(base, tc.automatic)
			prior := tfsdk.State(serverPlan(t, r, start+tc.previous+`"retention":7}`))
			out := serverUpdate(t, r, prior, start+`"retention":8,"database_ids":[2,4]}`)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("an incomplete snapshot cannot authorize dropping a newly observed database")
			}
		})
	}
}

func TestServerBackupPlanConflictingSchedule(t *testing.T) {
	const item = "/api/orgs/test/servers/3/database/backups/12"
	const base = `{"organization":"test","server_id":3,"id":12,"storage_provider_id":6,"database_ids":[2,4],"include_new_databases":false,`
	const prior = base + `"frequency":"daily","time":"12:00","retention":7,"effective_database_ids":[2,4]}`
	const fresh = `{"data":{"id":"12","attributes":{"storage_provider_id":6,"schedule":"daily","time":"12:00","retention":7,"include_new_databases":false,"database_ids":[2,4],"status":"installed"}}}`
	const plan = base + `"frequency":"daily","time":"12:00","day":"3","retention":8}`
	const config = base + `"frequency":"weekly","time":"12:00","day":"3","retention":8}`
	r := &serverBackupConfigurationResource{client: serverMockClient(t, serverAPIStep{"GET " + item, "", 200, fresh})}
	state := tfsdk.State(serverPlan(t, r, prior))
	out := serverUpdate(t, r, state, plan, config)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(state.Raw) {
		t.Fatal("a retained daily frequency and a planned weekly day cannot be applied together")
	}
}
