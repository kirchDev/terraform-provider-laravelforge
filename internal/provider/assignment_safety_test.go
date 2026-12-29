package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
)

func TestTeamMembershipWriteGuards(t *testing.T) {
	const base = "/api/orgs/test/teams/9"
	const get = "GET " + base + "/members"
	team := serverAPIStep{"GET " + base, "", 200, `{"data":{"id":"9","attributes":{"name":"Ops"}}}`}
	const initial = `{"organization":"test","id":9,"name":"Ops","users":[{"id":7,"role_id":8}]}`
	const rename = `{"organization":"test","id":9,"name":"Support"}`
	const members = `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"8"}}}}]}`
	for _, tc := range []struct{ name, reply string }{
		{"member added", `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"8"}}}},{"id":"11","relationships":{"role":{"data":null}}}]}`},
		{"role changed", `{"data":[{"id":"7","relationships":{"role":{"data":{"id":"9"}}}}]}`},
		{"role not returned", `{"data":[{"id":"7"}]}`},
		{"links only", `{"data":[{"id":"7","relationships":{"role":{"links":{"self":"role"}}}}]}`},
		{"invalid list", `{"data":null}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &teamResource{client: serverMockClient(t, team, serverAPIStep{get, "", 200, tc.reply})}
			prior := tfsdk.State(serverPlan(t, r, initial))
			out := serverUpdate(t, r, prior, rename)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("unsafe membership change accepted")
			}
		})
	}
	t.Run("preserve actual default role", func(t *testing.T) {
		r := &teamResource{client: serverMockClient(t,
			team,
			serverAPIStep{get, "", 200, members},
			serverAPIStep{"PUT " + base, `{"name":"Support","users":[{"id":7,"role":{"id":8}}]}`, 200, ""},
			serverAPIStep{"GET " + base, "", 200, `{"data":{"id":"9","attributes":{"name":"Support"}}}`},
			serverAPIStep{get, "", 200, members},
		)}
		cfg := strings.Replace(initial, `,"role_id":8`, "", 1)
		prior := tfsdk.State(serverPlan(t, r, cfg))
		out := serverUpdate(t, r, prior, strings.Replace(cfg, "Ops", "Support", 1))
		checkServerDiags(t, out.Diagnostics)
		var old, got teamResourceModel
		orgCheck(t, prior.Get(t.Context(), &old))
		orgCheck(t, out.State.Get(t.Context(), &got))
		if !got.Users.Equal(old.Users) {
			t.Fatal("implicitly took ownership of a default member role")
		}
	})
	t.Run("validation repeated at apply", func(t *testing.T) {
		r := &teamResource{client: serverMockClient(t)}
		out := serverCreate(t, r, `{"organization":"test","name":"Admin","users":[],"invites":[{"email":"new@example.org"}]}`)
		if !out.Diagnostics.HasError() {
			t.Fatal("accepted simultaneous invitations and authoritative users")
		}
	})
}

func TestRolePermissionWriteGuards(t *testing.T) {
	const item = "/api/orgs/test/roles/7"
	const get = "GET " + item + "/permissions"
	role := serverAPIStep{"GET " + item, "", 200, `{"data":{"id":"7","attributes":{"name":"Ops"}}}`}
	const priorJSON = `{"organization":"test","id":"7","name":"Ops","permissions":["server:view"]}`
	const correct = `{"data":[{"id":"12","attributes":{"name":"server:view"}}]}`
	for _, tc := range []struct{ label, body string }{
		{"changed", `{"data":[{"id":"12","attributes":{"name":"site:manage-deploys"}}]}`},
		{"empty name", `{"data":[{"id":"12","attributes":{}}]}`},
		{"duplicate", `{"data":[{"id":"12","attributes":{"name":"server:view"}},{"id":"13","attributes":{"name":"server:view"}}]}`},
	} {
		t.Run(tc.label, func(t *testing.T) {
			r := &orgRoleResource{client: serverMockClient(t, role, serverAPIStep{get, "", 200, tc.body})}
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			out := serverUpdate(t, r, prior, `{"organization":"test","id":"7","name":"New"}`)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("rewrote unknown or changed permissions")
			}
		})
	}
	t.Run("mandatory permission retained", func(t *testing.T) {
		r := &orgRoleResource{client: serverMockClient(t,
			role,
			serverAPIStep{get, "", 200, correct},
			serverAPIStep{"PUT " + item, `{"name":"Ops","permissions":[]}`, 200, ""},
			serverAPIStep{"GET " + item, "", 200, `{"data":{"id":"7","attributes":{"name":"Ops"}}}`},
			serverAPIStep{get, "", 200, correct},
		)}
		prior := tfsdk.State(serverPlan(t, r, priorJSON))
		out := serverUpdate(t, r, prior, strings.Replace(priorJSON, `"server:view"`, "", 1))
		if !out.Diagnostics.HasError() || !strings.Contains(out.Diagnostics.Errors()[0].Detail(), "mandatory") || !out.State.Raw.Equal(prior.Raw) {
			t.Fatal("role update claimed mandatory permissions were removed")
		}
	})
}

func TestBackupWriteGuards(t *testing.T) {
	const item = "/api/orgs/test/servers/3/database/backups/7"
	const priorJSON = `{"organization":"test","server_id":3,"id":7,"name":"copy","frequency":"hourly","storage_provider_id":9,"include_new_databases":true,"database_ids":[1],"effective_database_ids":[1,2],"retention":7}`
	const current = `{"data":{"id":"7","attributes":{"name":"copy","storage_provider_id":9,"schedule":"hourly","database_ids":[1,2,3],"include_new_databases":true,"retention":7,"status":"installed","directory":"db","bucket":"old"}}}`
	const update = `{"organization":"test","server_id":3,"id":7,"storage_provider_id":9,"name":"copy","frequency":"hourly","database_ids":[1],"retention":8}`
	const preserved = `{"storage_provider_id":9,"name":"copy","frequency":"hourly","database_ids":[1,2,3],"retention":8,"include_new_databases":true,"directory":"db","bucket":"old"}`
	for _, tc := range []struct{ name, reply, cfg string }{
		{"IDs missing", strings.Replace(current, `"database_ids":[1,2,3],`, "", 1), update},
		{"automatic flag missing", strings.Replace(current, `"include_new_databases":true,`, "", 1), update},
		{"IDs removed", strings.Replace(current, "[1,2,3]", "[1]", 1), update},
		{"other provider", current, strings.Replace(update, "9", "10", 1)},
		{"deactivation drops new ID", current, strings.Replace(update, `"database_ids":[1]`, `"database_ids":[1,2],"include_new_databases":false`, 1)},
		{"retention conflict", strings.Replace(current, `"retention":7`, `"retention":9`, 1), update},
		{"still updating", strings.Replace(current, `"installed"`, `"updating"`, 1), update},
		{"name conflict", strings.Replace(current, `"copy"`, `"changed"`, 1), update},
		{"new destination", current, strings.Replace(update, `"name":"copy"`, `"name":"copy","bucket":"new"`, 1)},
		{"notification conflict", strings.Replace(current, `"directory":"db"`, `"directory":"db","notify_email":"elsewhere@example.com"`, 1), strings.Replace(update, `"name":"copy"`, `"name":"copy","notification_email":"review@example.com"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverBackupConfigurationResource{client: serverMockClient(t, serverAPIStep{"GET " + item, "", 200, tc.reply})}
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			out := serverUpdate(t, r, prior, tc.cfg)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("unsafe backup change accepted")
			}
		})
	}
	for _, tc := range []struct {
		name, reply string
		fail        bool
	}{
		{"new automatic ID preserved", current, false},
		{"matching name with missing IDs", strings.Replace(current, `"database_ids":[1,2,3],`, "", 1), true},
		{"different schedule ID", strings.Replace(current, `"id":"7"`, `"id":"8"`, 1), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverBackupConfigurationResource{client: serverMockClient(t,
				serverAPIStep{"GET " + item, "", 200, current},
				serverAPIStep{"PUT " + item, preserved, 202, ""},
				serverAPIStep{"GET " + item, "", 200, strings.Replace(tc.reply, `"retention":7`, `"retention":8`, 1)},
			)}
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			out := serverUpdate(t, r, prior, update)
			if out.Diagnostics.HasError() != tc.fail {
				t.Fatalf("unexpected backup diagnostics %v", out.Diagnostics)
			}
		})
	}
}
