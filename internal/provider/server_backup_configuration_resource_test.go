package provider

import (
	"fmt"
	"io"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestServerBackupConfigurationAsyncLifecycle(t *testing.T) {
	const path = "/api/orgs/test/servers/3/database/backups"
	const config = `{"organization":"test","server_id":3,"name":"daily","storage_provider_id":9,"frequency":"daily","time":"13:37","database_ids":[2,1],"retention":7,"include_new_databases":true,"notification_email":"ops@example.com"}`
	const postBody = `{"name":"daily","storage_provider_id":9,"frequency":"daily","time":"13:37","database_ids":[2,1],"retention":7,"include_new_databases":true,"notification_email":"ops@example.com"}`
	const attrs = `{"name":"daily","storage_provider_id":9,"provider":"s3","bucket":"default","directory":"db","schedule":"Daily","time":"13:37:00","database_ids":["1",2,3],"include_new_databases":true,"retention":7,"notify_email":"ops@example.com","status":"installed"}`
	const oldItem = `{"id":"12","attributes":` + attrs + `}`
	const item = `{"id":"14","attributes":` + attrs + `}`
	const response = `{"data":` + item + `}`
	const newAttrs = `{"name":"daily","storage_provider_id":9,"provider":"s3","bucket":"default","directory":"db","schedule":"weekly","time":"17:00","day_of_week":0,"database_ids":[1,3],"include_new_databases":true,"retention":4,"notify_email":null,"status":"installed"}`
	const refreshed = `{"data":{"id":"14","attributes":` + newAttrs + `}}`
	const update = `{"organization":"test","server_id":3,"id":14,"name":"daily","storage_provider_id":9,"frequency":"weekly","day":"0","time":"17:00","database_ids":[1],"retention":4,"include_new_databases":true,"notification_email":""}`
	const updateBody = `{"name":"daily","bucket":"default","directory":"db","storage_provider_id":9,"frequency":"weekly","day":"0","time":"17:00","database_ids":[1,3],"retention":4,"include_new_databases":true,"notification_email":null}`
	const get = "GET " + path + "/14"
	c := serverMockClient(t,
		serverAPIStep{"GET " + path, "", 200, `{"data":[` + oldItem + `]}`},
		serverAPIStep{"POST " + path, postBody, 202, ""},
		serverAPIStep{"GET " + path, "", 200, `{"data":[` + oldItem + `,{"id":"13","attributes":` + strings.Replace(attrs, `"retention":7`, `"retention":11`, 1) + `}],"meta":{"next_cursor":"more"}}`},
		serverAPIStep{"GET " + path + "?page%5Bcursor%5D=more", "", 200, `{"data":[` + item + `]}`},
		serverAPIStep{get, "", 200, response},
		serverAPIStep{get, "", 200, response}, // preserve computed defaults before the PUT
		serverAPIStep{"PUT " + path + "/14", updateBody, 202, ""},
		serverAPIStep{get, "", 200, response}, // the previous values may still be visible
		serverAPIStep{get, "", 200, refreshed},
		serverAPIStep{get, "", 200, refreshed},
		serverAPIStep{get, "", 200, refreshed},
		serverAPIStep{"DELETE " + path + "/14", "", 202, ""},
		serverAPIStep{get, "", 404, ""},
	)
	r := &serverBackupConfigurationResource{client: c}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	var m serverBackupConfigurationResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	var requested, actual []int64
	checkServerDiags(t, m.DatabaseIDs.ElementsAs(t.Context(), &requested, false))
	checkServerDiags(t, m.EffectiveDatabaseIDs.ElementsAs(t.Context(), &actual, false))
	if m.ID.ValueInt64() != 14 || !slices.Equal(requested, []int64{2, 1}) || !slices.Equal(actual, []int64{1, 2, 3}) || m.Time.ValueString() != "13:37" {
		t.Fatal("failed to distinguish requested and automatically added database IDs")
	}
	changed := serverUpdate(t, r, created.State, update)
	checkServerDiags(t, changed.Diagnostics)
	checkServerDiags(t, changed.State.Get(t.Context(), &m))
	if m.Retention.ValueInt64() != 4 || m.Day.ValueString() != "0" || !m.NotifyEmail.IsNull() || m.NotificationEmail.IsNull() {
		t.Fatal("schedule or notification fields did not converge")
	}
	imported := serverImport(t, r, "test/3/14")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if m.Frequency.ValueString() != "weekly" || m.Day.ValueString() != "0" || len(m.DatabaseIDs.Elements()) != 2 || !m.IncludeNewDatabases.ValueBool() {
		t.Fatal("incomplete backup import")
	}
	data := serverDataRead(t, &serverBackupConfigurationDataSource{client: c}, `{"organization":"test","server_id":3,"id":14}`)
	var d serverBackupConfigurationDataSourceModel
	checkServerDiags(t, data.Get(t.Context(), &d))
	if !d.DatabaseIDs.Equal(m.DatabaseIDs) || !d.IncludeNewDatabases.ValueBool() || !d.Frequency.Equal(m.Frequency) {
		t.Fatal("data source and resource disagree")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: changed.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestUnnamedBackupRefreshRequiresIdentity(t *testing.T) {
	const path = "GET /api/orgs/test/servers/3/database/backups/14"
	const item = `{"data":{"type":"backupConfigurations","id":"14","attributes":{"name":"","storage_provider_id":9,"schedule":"daily","database_ids":[1],"retention":7,"include_new_databases":false,"status":"installed"}}}`
	for _, reply := range []string{
		strings.Replace(item, `"14"`, `"15"`, 1),
		strings.Replace(item, `"14"`, `"0"`, 1),
		strings.Replace(item, `"id":"14",`, "", 1),
		strings.Replace(item, `"backupConfigurations"`, `"databases"`, 1),
	} {
		r := &serverBackupConfigurationResource{client: serverMockClient(t,
			serverAPIStep{path, "", 200, item},
			serverAPIStep{path, "", 200, reply},
		)}
		state := serverImport(t, r, "test/3/14")
		response := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &response)
		if !response.Diagnostics.HasError() || !response.State.Raw.Equal(state.Raw) {
			t.Fatal("unnamed backup was rebound or removed after mismatched refresh")
		}
	}
}

func TestServerBackupConfigurationAmbiguousCreation(t *testing.T) {
	const path = "/api/orgs/test/servers/3/database/backups"
	const attrs = `{"name":"daily","storage_provider_id":9,"schedule":"daily","database_ids":[1],"retention":7,"include_new_databases":false}`
	r := &serverBackupConfigurationResource{client: serverMockClient(t,
		serverAPIStep{"GET " + path, "", 200, `{"data":[]}`},
		serverAPIStep{"POST " + path, `{"storage_provider_id":9,"frequency":"daily","database_ids":[1],"retention":7,"include_new_databases":false}`, 202, ""},
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"20","attributes":` + attrs + `},{"id":"21","attributes":` + attrs + `}]}`},
	)}
	resp := serverCreate(t, r, `{"organization":"test","server_id":3,"storage_provider_id":9,"frequency":"daily","database_ids":[1],"retention":7,"include_new_databases":false}`)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "multiple") {
		t.Fatal("ambiguous create must not adopt a backup")
	}
}

func TestServerBackupValidation(t *testing.T) {
	r := &serverBackupConfigurationResource{client: serverMockClient(t)}
	for _, extra := range []string{
		`"frequency":"daily","retention":0,"database_ids":[1]`,
		`"frequency":"daily","retention":9,"database_ids":[]`,
		`"frequency":"daily","retention":9,"database_ids":[1,1]`,
		`"frequency":"unknown","retention":9,"database_ids":[1]`,
		`"frequency":"weekly","retention":9,"database_ids":[1],"day":"7"`,
		`"frequency":"daily","retention":9,"database_ids":[1],"day":"3","time":"13:37"`,
		`"frequency":"custom","retention":9,"database_ids":[1],"time":"13:37","cron":"* * * * *"`,
		`"frequency":"weekly","retention":9,"database_ids":[1],"cron":"* * * * *"`,
		`"frequency":"hourly","retention":9,"database_ids":[1],"time":"13:37"`,
		`"frequency":"daily","retention":9,"database_ids":[1],"time":"25:00"`,
		`"frequency":"daily","retention":9,"database_ids":[1],"notification_email":"invalid"`,
	} {
		cfg := serverConfig(t, r, `{"organization":"test","server_id":4,"storage_provider_id":7,`+extra+"}")
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: cfg}, &resp)
		if !resp.Diagnostics.HasError() {
			t.Errorf("accepted invalid backup config %s", extra)
		}
	}
}

func TestServerBackupInstanceTimestamp(t *testing.T) {
	const path = "GET /api/orgs/test/servers/3/database/backups/4/instances/5"
	for _, tc := range []struct{ raw, want string }{
		{"null", ""}, {"1793558100", "1793558100"}, {`"2026-11-01T18:35:00Z"`, "2026-11-01T18:35:00Z"},
	} {
		c := serverMockClient(t, serverAPIStep{path, "", 200, `{"data":{"id":"5","attributes":{"status":"complete","is_partial":"false","size":50,"finished_at":` + tc.raw + `}}}`})
		state := serverDataRead(t, &serverBackupInstanceDataSource{client: c}, `{"organization":"test","server_id":3,"backup_configuration_id":4,"id":5}`)
		var m serverBackupInstanceDataSourceModel
		checkServerDiags(t, state.Get(t.Context(), &m))
		if m.FinishedAt.ValueString() != tc.want || m.FinishedAt.IsNull() != (tc.raw == "null") {
			t.Errorf("unexpected timestamp %s", m.FinishedAt)
		}
	}
}

func TestAccServerBackupConfiguration(t *testing.T) {
	for _, name := range []string{"Forge-generated", ""} {
		t.Run("name="+name, func(t *testing.T) {
			testAccServerBackupName(t, name)
		})
	}
}

func testAccServerBackupName(t *testing.T, name string) {
	const endpoint = "/api/orgs/test/servers/3/database/backups"
	var mu sync.Mutex
	installed := false
	writes, retention := 0, 7
	automatic := true
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		ids := `[2,"4"]`
		if automatic || writes == 3 {
			ids = `["4",2,"9"]`
		}
		backupTime := "13:37"
		if writes > 1 {
			backupTime = "13:30"
		}
		item := fmt.Sprintf(`{"id":"12","type":"backupConfigurations","attributes":{"name":%q,"directory":"default","provider":"s3","bucket":"auto","schedule":"daily","time":"%s:00","storage_provider_id":6,"database_ids":%s,"include_new_databases":%t,"retention":%d,"status":"installed","notify_email":"ops@example.com"}}`, name, backupTime, ids, automatic, retention)
		switch req.Method + " " + req.URL.RequestURI() {
		case "GET " + endpoint:
			if !installed {
				item = ""
			}
			_, _ = io.WriteString(w, `{"data":[`+item+`]}`)
		case "GET " + endpoint + "/12":
			if !installed {
				w.WriteHeader(404)
				return
			}
			_, _ = io.WriteString(w, `{"data":`+item+`}`)
		case "POST " + endpoint, "PUT " + endpoint + "/12":
			writes++
			if (req.Method == "POST") == installed {
				t.Error("wrong mutation for backup schedule")
			}
			wantIDs := []any{float64(2), float64(4)}
			if writes == 2 || writes == 3 {
				wantIDs = append(wantIDs, float64(9))
			}
			if writes > 1 {
				retention = 8
				backupTime = "13:30"
			}
			automatic = writes < 3
			want := map[string]any{
				"storage_provider_id": float64(6), "frequency": "daily", "time": backupTime, "retention": float64(retention),
				"database_ids": wantIDs, "include_new_databases": automatic,
			}
			if req.Method == "PUT" {
				want["name"] = name
				want["bucket"] = "auto"
				want["directory"] = "default"
				want["notification_email"] = "ops@example.com"
			}
			if !reflect.DeepEqual(decodeBody(req), want) {
				t.Errorf("unexpected fields or database IDs on backup write %d", writes)
			}
			installed = true
			w.WriteHeader(202)
		case "DELETE " + endpoint + "/12":
			installed = false
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected backup request %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_server_backup_configuration.test"
	const initial = `
resource "laravelforge_server_backup_configuration" "test" {
  organization = "test"
  server_id = 3
  storage_provider_id = 6
  frequency = "daily"
  time = "13:37"
  retention = 7
  database_ids = [2, 4]
  include_new_databases = true
}
`
	unsupported := strings.Replace(initial, "retention = 7", "retention = 8", 1)
	updated := strings.Replace(unsupported, "13:37", "13:30", 1)
	manual := strings.Replace(updated, "true", "false", 1)
	preserved := strings.Replace(manual, "[2, 4]", "[2, 4, 9]", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: initial, Check: acctest.ComposeAggregateTestCheckFunc(
				acctest.TestCheckResourceAttr(rn, "name", name),
				acctest.TestCheckResourceAttr(rn, "database_ids.#", "2"),
				acctest.TestCheckResourceAttr(rn, "effective_database_ids.#", "3"),
				acctest.TestCheckResourceAttr(rn, "notification_email", "ops@example.com"),
			)},
			{Config: initial, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: unsupported, PlanOnly: true, ExpectError: regexp.MustCompile("Backup time cannot be preserved")},
			{Config: updated, Check: acctest.TestCheckResourceAttr(rn, "effective_database_ids.2", "9")},
			{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: manual, PlanOnly: true, ExpectError: regexp.MustCompile("Preserve automatic database assignments")},
			{Config: preserved, Check: acctest.TestCheckResourceAttr(rn, "effective_database_ids.#", "3")},
			{Config: manual, Check: acctest.TestCheckResourceAttr(rn, "effective_database_ids.#", "2")},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/12"},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != 4 || installed {
		t.Fatal("unexpected backup schedule lifecycle")
	}
}
