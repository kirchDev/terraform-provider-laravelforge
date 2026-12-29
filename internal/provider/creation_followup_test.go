package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestServerSettingsConfirmation(t *testing.T) {
	const ready = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"aws","type":"web","is_ready":true,"timezone":"UTC"}}}`
	const put = "PUT /api/orgs/test/servers/9"
	const zone = `{"timezone":"Europe/Berlin"}`
	for _, tc := range []struct {
		name    string
		putCode int
		reply   string
		getCode int
		result  string
		warn    string
	}{
		{"invalid zone", 422, `{"message":"not-for-diagnostics"}`, 0, "", "422"},
		{"no write permission", 403, `{"message":"not-for-diagnostics"}`, 0, "", "403"},
		{"unavailable", 500, "", 0, "", "500"},
		{"accepted, interrupted GET", 204, "", 503, "", "503"},
		{"accepted, GET not visible", 200, ready, 404, "", "404"},
		{"empty success, GET not visible", 204, "", 404, "", "404"},
		{"accepted, stale GET", 200, ready, 200, ready, "different values"},
		{"accepted, unauthorized GET", 200, ready, 401, "", "401"},
		{"accepted, unsupported GET", 200, ready, 501, "", "501"},
		{"accepted, wrong GET type", 200, ready, 200, strings.Replace(ready, `"servers"`, `"sites"`, 1), "GET"},
		{"accepted, no longer ready", 200, ready, 200, pendingServerResponse, "GET"},
		{"accepted, omitted readiness", 200, ready, 200, strings.Replace(ready, `"is_ready":true,`, "", 1), "GET"},
		{"accepted, null readiness", 200, ready, 200, strings.Replace(ready, `"is_ready":true`, `"is_ready":null`, 1), "GET"},
		{"accepted, no settings", 200, ready, 200, strings.Replace(ready, `,"timezone":"UTC"`, "", 1), "GET"},
		{"missing PUT document", 200, `{}`, 0, "", "invalid success response"},
		{"null PUT data", 200, `{"data":null}`, 0, "", "invalid success response"},
		{"missing PUT identity", 200, `{"data":{"type":"servers"}}`, 0, "", "invalid success response"},
		{"missing PUT type", 200, `{"data":{"id":"9"}}`, 0, "", "invalid success response"},
		{"conflicting PUT IDs", 200, `{"data":{"id":"9","type":"servers","attributes":{"id":10}}}`, 0, "", "conflicting server identity"},
		{"zero PUT attribute ID", 200, `{"data":{"id":"9","type":"servers","attributes":{"id":0}}}`, 0, "", "conflicting server identity"},
		{"wrong PUT identity", 200, `{"data":{"type":"servers","id":"10"}}`, 0, "", "PUT"},
		{"wrong PUT resource", 200, `{"data":{"type":"sites","id":"9"}}`, 0, "", "PUT"},
		{"bad PUT representation", 200, `{"data":[{"id":"9"}]}`, 0, "", "PUT"},
		{"forbidden GET", 204, "", 403, `{"message":"not-for-diagnostics"}`, "denied read access"},
		{"wrong GET identity", 204, "", 200, `{"data":{"type":"servers","id":"10"}}`, "invalid or conflicting server response"},
		{"malformed GET", 204, "", 200, `{"data":{"id":"9","attributes":{"is_ready":"not-for-diagnostics"}}}`, "GET"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []serverAPIStep{
				{"POST /api/orgs/test/servers", pendingServerBody, 202, pendingServerResponse},
				{pendingServerGet, "", 200, ready},
				{put, zone, tc.putCode, tc.reply},
			}
			if tc.getCode > 0 {
				steps = append(steps, serverAPIStep{pendingServerGet, "", tc.getCode, tc.result})
			}
			steps = append(steps,
				serverAPIStep{pendingServerGet, "", 200, ready},
				serverAPIStep{pendingServerGet, "", 200, ready},
				serverAPIStep{put, zone, 422, `{"message":"not-for-diagnostics"}`},
			)
			r := &serverResource{client: serverMockClient(t, steps...)}
			resp := serverCreate(t, r, pendingServerInput)
			for _, d := range resp.Diagnostics {
				if strings.Contains(d.Detail(), "not-for-diagnostics") {
					t.Fatal("diagnostic disclosed a response body")
				}
			}
			checkServerDiags(t, resp.Diagnostics)
			if resp.Diagnostics.WarningsCount() != 1 {
				t.Fatal("missing server settings warning")
			}
			detail := resp.Diagnostics.Warnings()[0].Detail()
			if strings.Contains(detail, "settings PUT was accepted") != (tc.getCode != 0) {
				t.Errorf("warning confused the settings write with confirmation: %s", detail)
			}
			for _, fragment := range []string{"ID 9", "timezone", tc.warn, "plan", "provisional"} {
				if !strings.Contains(detail, fragment) {
					t.Errorf("settings warning lacks %q", fragment)
				}
			}
			var bound serverResourceModel
			checkServerDiags(t, resp.State.Get(t.Context(), &bound))
			if bound.ID.ValueInt64() != 9 || !bound.IsReady.ValueBool() || bound.Timezone.ValueString() != "Europe/Berlin" {
				t.Fatal("ready identity or configured settings lost")
			}
			refreshed := resource.ReadResponse{State: resp.State}
			r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &refreshed)
			checkServerDiags(t, refreshed.Diagnostics)
			checkServerDiags(t, refreshed.State.Get(t.Context(), &bound))
			if bound.ID.ValueInt64() != 9 || bound.Timezone.ValueString() != "UTC" {
				t.Fatal("refresh did not reveal the observed timezone")
			}
			updated := serverUpdate(t, r, refreshed.State, pendingServerInput)
			if !updated.Diagnostics.HasError() || !updated.State.Raw.Equal(refreshed.State.Raw) || strings.Contains(updated.Diagnostics.Errors()[0].Detail(), "not-for-diagnostics") {
				t.Fatal("a subsequent rejected Update must fail and preserve its binding")
			}
		})
	}
}

func TestServerProvisioningReadWarningAndMissingImport(t *testing.T) {
	r := &serverResource{client: serverMockClient(t,
		serverAPIStep{pendingServerGet, "", 200, pendingServerResponse},
		serverAPIStep{pendingServerGet, "", 404, ""},
		serverAPIStep{pendingServerGet, "", 404, ""},
	)}
	p := serverPlan(t, r, "null")
	imported := resource.ImportStateResponse{}
	imported.State.Schema, imported.State.Raw = p.Schema, p.Raw
	r.ImportState(t.Context(), resource.ImportStateRequest{ID: "test/9"}, &imported)
	checkServerDiags(t, imported.Diagnostics)
	read := resource.ReadResponse{State: imported.State}
	r.Read(t.Context(), resource.ReadRequest{State: imported.State}, &read)
	checkServerDiags(t, read.Diagnostics)
	if read.Diagnostics.WarningsCount() != 1 || !strings.Contains(read.Diagnostics.Warnings()[0].Detail(), "ID 9") {
		t.Fatal("pending imported server did not warn")
	}
	missing := resource.ReadResponse{State: read.State}
	r.Read(t.Context(), resource.ReadRequest{State: read.State}, &missing)
	if !missing.Diagnostics.HasError() || !missing.State.Raw.Equal(read.State.Raw) {
		t.Fatal("404 lost a provisioning server")
	}
	unconfirmed := resource.ReadResponse{State: imported.State}
	r.Read(t.Context(), resource.ReadRequest{State: imported.State}, &unconfirmed)
	checkServerDiags(t, unconfirmed.Diagnostics)
	if !unconfirmed.State.Raw.IsNull() {
		t.Fatal("a missing import without observed provisioning must remain missing")
	}
}

func TestActionReadErrors(t *testing.T) {
	const base = "/api/orgs/test/servers/11/background-processes"
	const process = base + "/88"
	const config = `{"organization":"test","server_id":11,"name":"queue","command":"work","user":"forge","processes":2,"running":true}`
	const stopped = `{"data":{"id":"88","type":"backgroundProcesses","attributes":{"command":"work","user":"forge","processes":2,"status":"stopped"}}}`
	for _, tc := range []struct {
		write, status int
		get           string
		recover       bool
	}{
		{403, 0, "", false}, {404, 0, "", false}, {422, 0, "", false}, {503, 0, "", false},
		{202, 403, "", false}, {202, 200, `{"data":{"id":"89"}}`, false},
		{202, 200, strings.Replace(stopped, "stopped", "fatal", 1), false},
		{202, 503, "", true}, {202, 408, "", true}, {202, 404, "", true},
	} {
		t.Run(fmt.Sprintf("action_%d_read_%d", tc.write, tc.status), func(t *testing.T) {
			steps := []serverAPIStep{
				{"POST " + base, `{"name":"queue","command":"work","user":"forge","processes":2}`, 202, `{"data":{"id":"88"}}`},
				{"GET " + process, "", 200, stopped},
				{"POST " + process + "/actions", `{"action":"start"}`, tc.write, ""},
			}
			if tc.status != 0 {
				steps = append(steps, serverAPIStep{"GET " + process, "", tc.status, tc.get})
			}
			r := &serverBackgroundProcessResource{backgroundProcessResource{client: serverMockClient(t, steps...)}}
			resp := serverCreate(t, r, config)
			if !tc.recover {
				if !resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 0 {
					t.Fatal("rejected action or invalid read was downgraded")
				}
				return
			}
			checkServerDiags(t, resp.Diagnostics)
			var m serverBackgroundProcessResourceModel
			checkServerDiags(t, resp.State.Get(t.Context(), &m))
			if m.ID.ValueInt64() != 88 || !m.Running.Equal(types.BoolValue(true)) || m.Status.ValueString() != "stopped" || resp.Diagnostics.WarningsCount() != 1 {
				t.Fatal("identity, requested input or last observed status missing")
			}
			for _, fragment := range []string{"accepted", "follow-up", "ID 88", "plan", fmt.Sprint(tc.status)} {
				if !strings.Contains(resp.Diagnostics.Warnings()[0].Detail(), fragment) {
					t.Errorf("action warning lacks %q", fragment)
				}
			}
		})
	}
}

// These resources return an ID directly. Their single confirmation GET
// deserves the same protection as a poll, including the team member lookup.
func TestDirectConfirmationAfterCreate(t *testing.T) {
	const base = "/api/orgs/test"
	const common = `{"organization":"test",`
	const template = `"name":"custom","content":"location / {}"`
	const recipe = `"name":"Inspect","user":"forge","script":"pwd"`
	const heartbeat = `"name":"alive","grace_period":60,"frequency":312480`
	const storage = `"name":"Backups","cloud_provider":"s3","region":"eu-west-2","credentials_wo_version":1`
	const credentials = `,"access_key_wo":"example-access","secret_key_wo":"example-secret"`
	for _, tc := range []struct {
		name                        string
		r                           resource.Resource
		collection, fields, payload string
	}{
		{"nginx_template", NewNginxTemplateResource(), "/servers/3/nginx/templates", `"server_id":3,` + template, template},
		{"recipe", NewRecipeResource(), "/recipes", recipe, recipe},
		{"team", NewTeamResource(), "/teams", `"name":"Ops"`, `"name":"Ops"`},
		{"team members", NewTeamResource(), "/teams", `"name":"Ops"`, `"name":"Ops"`},
		{"site_heartbeat", NewSiteHeartbeatResource(), "/servers/3/sites/9/heartbeats", `"server_id":3,"site_id":9,` + heartbeat, heartbeat},
		{"org_storage_provider", NewOrgStorageProviderResource(), "/storage-providers", storage, `"name":"Backups","provider":"s3","region":"eu-west-2","access_key":"example-access","secret_key":"example-secret"`},
	} {
		for _, code := range []int{503, 404, 403, 200} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, code), func(t *testing.T) {
				item := base + tc.collection + "/22"
				steps := []serverAPIStep{{"POST " + base + tc.collection, "{" + tc.payload + "}", 201, `{"data":{"id":"22"}}`}}
				if tc.name == "team members" {
					steps = append(steps, serverAPIStep{"GET " + item, "", 200, `{"data":{"id":"22","attributes":{"name":"Ops"}}}`})
					item += "/members"
				}
				reply := `{"message":"example-secret"}`
				if code == 200 {
					reply = `{"data":{"id":"23","attributes":{"name":"wrong item"}}}`
				}
				steps = append(steps, serverAPIStep{"GET " + item, "", code, reply})
				c := serverMockClient(t, steps...)
				var configured resource.ConfigureResponse
				tc.r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: c}, &configured)
				checkServerDiags(t, configured.Diagnostics)
				plan := common + tc.fields + "}"
				config := plan
				if tc.name == "org_storage_provider" {
					config = common + tc.fields + credentials + "}"
				}
				resp := serverCreate(t, tc.r, plan, config)
				if code != 503 && code != 404 {
					if !resp.Diagnostics.HasError() || resp.Diagnostics.WarningsCount() != 0 || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "example-secret") {
						t.Fatal("denied or invalid confirmation was masked or leaked data")
					}
					return
				}
				checkServerDiags(t, resp.Diagnostics)
				want := serverPlan(t, tc.r, common+`"id":22,`+tc.fields+"}")
				warnings := resp.Diagnostics.Warnings()
				if !resp.State.Raw.Equal(want.Raw) || !resp.State.Raw.IsFullyKnown() || len(warnings) != 1 || !strings.Contains(warnings[0].Detail(), "ID 22") || strings.Contains(warnings[0].Detail(), "example-secret") {
					t.Error("lost identity or inputs, disclosed a secret or failed to report the interruption")
				}
			})
		}
	}
}
