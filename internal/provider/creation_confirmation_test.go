package provider

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Test the real HTTP paths, including collections that take a baseline
// before the POST. A failed read must preserve every configured attribute,
// even where the plan has sets, nested credentials or creation-only inputs.
func TestCreationConfirmationInterrupted(t *testing.T) {
	const base = "/api/orgs/test/servers/3"
	const scope = `{"organization":"test","server_id":3,`
	const job = `"command":"run","user":"root","frequency":"hourly","heartbeat":false`
	const rule = `"name":"private","path":"/admin","credentials":[{"username":"app","password_version":1}]`
	const monitor = `"type":"cpu_load","operator":"gte","threshold":2.5,"notify":"ops@example.com"`
	const firewall = `"type":"allow","name":"web","port":"443","ip_address":"192.0.2.1"`
	const backup = `"name":"daily","storage_provider_id":9,"frequency":"daily","time":"13:37","database_ids":[2,1],"retention":7,"include_new_databases":true,"notification_email":"ops@example.com"`
	const redirect = `"from":"^/a$","to":"/b","type":"redirect"`
	const hook = `"url":"https://example.test/notify"`
	const balancer = `"domain":"example.test","balancing":[{"server_id":4,"weight":1}]`
	for _, tc := range []struct {
		name         string
		r            resource.Resource
		collection   string
		baseline     bool
		fields, post string
	}{
		{"database", NewDatabaseResource(), "/database/schemas", false, `"name":"app"`, `"name":"app"`},
		{"database_user", NewDatabaseUserResource(), "/database/users", false, `"name":"app","password_wo_version":1,"read_only":true,"database_ids":[2,3]`, `"name":"app","password":"one-time","read_only":true,"database_ids":[2,3]`},
		{"firewall_rule", NewFirewallRuleResource(), "/firewall-rules", true, firewall, firewall},
		{"monitor", NewMonitorResource(), "/monitors", false, monitor, monitor},
		{"security_rule", NewSecurityRuleResource(), "/sites/4/security-rules", false, `"site_id":4,` + rule, `"name":"private","path":"/admin","credentials":[{"username":"app","password":"one-time"}]`},
		{"server_backup_configuration", NewServerBackupConfigurationResource(), "/database/backups", true, backup, backup},
		{"server_php_version", NewServerPhpVersionResource(), "/php/versions", true, `"version":"8.6","cli_default":false`, `"version":"php86","cli_default":false`},
		{"server_ssh_key", NewServerSSHKeyResource(), "/ssh-keys", true, `"name":"laptop","username":"app","public_key":"ssh-ed25519 mock"`, `"name":"laptop","user":"app","key":"ssh-ed25519 mock"`},
		{"scheduled_job", NewScheduledJobResource(), "/scheduled-jobs", false, job, job},
		{"site_scheduled_job", NewSiteScheduledJobResource(), "/sites/4/scheduled-jobs", false, `"site_id":4,` + job, job},
		{"redirect_rule", NewRedirectRuleResource(), "/sites/4/redirect-rules", true, `"site_id":4,` + redirect, redirect},
		{"webhook", NewWebhookResource(), "/sites/4/webhooks", true, `"site_id":4,` + hook, hook},
		{"daemon", NewDaemonResource(), "/background-processes", false, `"command":"work","user":"forge"`, `"name":"Terraform daemon","command":"work","user":"forge","processes":1`},
		{"worker", NewWorkerResource(), "/background-processes", false, `"command":"work","user":"forge","name":"queue","processes":1`, `"name":"queue","command":"work","user":"forge","processes":1`},
		{"site", NewSiteResource(), "/sites", false, `"name":"app.test","type":"php","deployment_retention":5`, `"name":"app.test","type":"php"`},
		{"load_balancer_site", NewLoadBalancerSiteResource(), "/sites/balancer", false, balancer, balancer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			endpoint := base + tc.collection
			item := endpoint + "/22"
			var steps []serverAPIStep
			if tc.baseline {
				steps = append(steps, serverAPIStep{"GET " + endpoint, "", 200, `{"data":[]}`})
			}
			plan := scope + tc.fields + "}"
			config := plan
			switch tc.name {
			case "database_user":
				config = scope + tc.fields + `,"password_wo":"one-time"}`
			case "security_rule":
				config = strings.Replace(plan, `"password_version":1`, `"password_version":1,"password":"one-time"`, 1)
			case "site":
				item = "/api/orgs/test/sites/22?include=tags"
			case "load_balancer_site":
				item = "/api/orgs/test/sites/22"
			}
			steps = append(steps,
				serverAPIStep{"POST " + endpoint, "{" + tc.post + "}", 202, `{"data":{"id":"22"}}`},
				serverAPIStep{"GET " + item, "", 503, `{"message":"private response"}`},
			)
			c := serverMockClient(t, steps...)
			var configured resource.ConfigureResponse
			tc.r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: c}, &configured)
			checkServerDiags(t, configured.Diagnostics)
			resp := serverCreate(t, tc.r, plan, config)
			checkServerDiags(t, resp.Diagnostics)
			want := serverPlan(t, tc.r, scope+`"id":22,`+tc.fields+"}")
			if !resp.State.Raw.Equal(want.Raw) || !resp.State.Raw.IsFullyKnown() {
				t.Error("confirmed ID and typed plan were not preserved")
			}
			warnings := resp.Diagnostics.Warnings()
			if len(warnings) != 1 || !strings.Contains(warnings[0].Detail(), "22") || strings.Contains(warnings[0].Detail(), "private response") {
				t.Errorf("expected actionable warning with ID and no raw response, got %v", warnings)
			}
		})
	}
}

// Exercise the framework's actual private state round trip. A 404 before
// confirmation must block the plan. A 404 after a ready refresh is drift.
func TestCreationConfirmationPrivateState(t *testing.T) {
	const collection = "/api/orgs/test/servers/3/database/schemas"
	const name = "laravelforge_database"
	const config = `{"organization":"test","server_id":3,"name":"app"}`
	var reads atomic.Int32
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.RequestURI() {
		case "POST " + collection:
			requireSiteBody(t, req, `{"name":"app"}`)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"data":{"id":"22"}}`)
		case "GET " + collection + "/22":
			switch reads.Add(1) {
			case 1:
				w.WriteHeader(http.StatusServiceUnavailable)
			case 2, 5:
				w.WriteHeader(http.StatusNotFound)
			case 3:
				_, _ = io.WriteString(w, `{"data":{"id":"22","attributes":{"status":"pending"}}}`)
			case 4:
				_, _ = io.WriteString(w, `{"data":{"id":"22","attributes":{"name":"app","status":"installed"}}}`)
			default:
				t.Error("unexpected extra read")
				w.WriteHeader(http.StatusBadRequest)
			}
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	check := pendingResourceReads(t, name, config)
	check(true, true)
	got := check(false, true)
	expected := tfprotov6.DynamicValue{JSON: []byte(`{"organization":"test","server_id":3,"id":22,"name":"app","status":"pending"}`)}
	want, err := expected.Unmarshal(got.Type())
	if err != nil || !got.Equal(want) {
		t.Fatal("sparse provisional read changed required inputs")
	}
	if check(false, false).IsNull() {
		t.Fatal("lost ready resource")
	}
	if !check(false, false).IsNull() {
		t.Fatal("ordinary deletion no longer detected")
	}
}

// Carry the private data through the real protocol. On refresh errors Core
// keeps the last persisted binding and uses it again on the next read.
func pendingResourceReads(t *testing.T, name, config string,
	checks ...func(*testing.T, tfprotov6.ProviderServer, *tfprotov6.ApplyResourceChangeResponse),
) func(wantError, wantPending bool) tftypes.Value {
	t.Helper()
	ctx := t.Context()
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, schema.Diagnostics)
	typ := schema.ResourceSchemas[name].ValueType()
	decode := func(dv *tfprotov6.DynamicValue) tftypes.Value {
		t.Helper()
		value, err := dv.Unmarshal(typ)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	configured, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		TerraformVersion: "1.11.0", Config: &tfprotov6.DynamicValue{JSON: []byte("{}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, configured.Diagnostics)
	prior := &tfprotov6.DynamicValue{JSON: []byte("null")}
	cfg := &tfprotov6.DynamicValue{JSON: []byte(config)}
	plan, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: name, PriorState: prior, ProposedNewState: cfg, Config: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, plan.Diagnostics)
	if decode(plan.PlannedState).IsFullyKnown() {
		t.Fatal("expected computed unknowns before apply")
	}
	applied, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName: name, PriorState: prior, PlannedState: plan.PlannedState, PlannedPrivate: plan.PlannedPrivate, Config: cfg,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, applied.Diagnostics)
	if !decode(applied.NewState).IsFullyKnown() || !strings.Contains(string(applied.Private), pendingCreationKey) {
		t.Fatal("missing known state or private confirmation marker")
	}
	for _, check := range checks {
		check(t, server, applied)
	}
	state, private := applied.NewState, applied.Private
	return func(wantError, wantPending bool) tftypes.Value {
		t.Helper()
		read, err := server.ReadResource(ctx, &tfprotov6.ReadResourceRequest{TypeName: name, CurrentState: state, Private: private})
		if err != nil {
			t.Fatal(err)
		}
		if wantError {
			if len(read.Diagnostics) == 0 || read.Diagnostics[0].Severity != tfprotov6.DiagnosticSeverityError {
				t.Fatal("missing read error while awaiting confirmation")
			}
			return decode(state)
		}
		checkProtocolDiagnostics(t, read.Diagnostics)
		if strings.Contains(string(read.Private), pendingCreationKey) != wantPending {
			t.Fatal("incorrect private state after read")
		}
		state, private = read.NewState, read.Private
		return decode(state)
	}
}

func TestCreationConfirmationInvitation(t *testing.T) {
	const base = "/api/orgs/test/teams/7/invites"
	const fields = `"organization":"test","team_id":7,"email":"ops@example.org","role_id":3`
	c := serverMockClient(t,
		serverAPIStep{"GET " + base, "", 200, `{"data":[]}`},
		serverAPIStep{"POST " + base, `{"email":"ops@example.org","role_id":3}`, 202, ""},
		serverAPIStep{"GET " + base, "", 200, `{"data":[{"id":"22","attributes":{"email":"ops@example.org"},"relationships":{"role":{"data":{"type":"predefinedRoles","id":"3"}}}}]}`},
		serverAPIStep{"GET " + base + "/22", "", 503, ""},
	)
	r := &orgTeamInviteResource{client: c}
	resp := serverCreate(t, r, "{"+fields+"}")
	checkServerDiags(t, resp.Diagnostics)
	want := serverPlan(t, r, `{"id":22,`+fields+"}")
	if len(resp.Diagnostics.Warnings()) != 1 || !resp.State.Raw.Equal(want.Raw) {
		t.Error("confirmed invitation lost or unreported")
	}
}

func TestCreationConfirmationFailures(t *testing.T) {
	const base = "/api/orgs/test/servers/3/database/schemas"
	const plan = `{"organization":"test","server_id":3,"name":"app"}`
	for _, tc := range []struct {
		name  string
		code  int
		reply string
	}{
		{"permission", 403, `{"message":"private response"}`},
		{"validation", 422, `{"message":"private response"}`},
		{"failed", 200, `{"data":{"id":"22","attributes":{"status":"failed"}}}`},
		{"wrong ID", 200, `{"data":{"id":"23","attributes":{"name":"app"}}}`},
		{"malformed", 200, `{"data":false}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"POST " + base, `{"name":"app"}`, 202, `{"data":{"id":"22"}}`},
				serverAPIStep{"GET " + base + "/22", "", tc.code, tc.reply},
			)
			resp := serverCreate(t, &databaseResource{client: c}, plan)
			if !resp.Diagnostics.HasError() || len(resp.Diagnostics.Warnings()) != 0 {
				t.Fatal("permanent error was downgraded")
			}
		})
	}
}

// Direct callers can bypass protocol filtering. Even with write-only values
// present in a synthetic plan, recovery must never persist the password.
func TestCreationConfirmationExcludesNestedPassword(t *testing.T) {
	const base = "/api/orgs/test/servers/3/sites/4/security-rules"
	const fields = `"organization":"test","server_id":3,"site_id":4,"name":"private","path":"/admin","credentials":[{"username":"app"`
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, `{"name":"private","path":"/admin","credentials":[{"username":"app","password":"one-time"}]}`, 202, `{"data":{"id":"22"}}`},
		serverAPIStep{"GET " + base + "/22", "", 503, ""},
	)
	r := &securityRuleResource{client: c}
	resp := serverCreate(t, r, "{"+fields+`,"password":"one-time"}]}`)
	checkServerDiags(t, resp.Diagnostics)
	want := serverPlan(t, r, `{"id":22,`+fields+"}]}")
	if !resp.State.Raw.Equal(want.Raw) {
		t.Error("write-only password leaked or username lost")
	}
}
func TestCreationConfirmationSiteMembership(t *testing.T) {
	const base = "/api/orgs/test/servers/3/sites"
	const cfg = `{"organization":"test","server_id":3,"name":"app.test","type":"php"}`
	for _, tc := range []struct {
		name      string
		code      int
		reply     string
		retryable bool
	}{
		{"interrupted", 503, "", true},
		{"denied", 403, "", false},
		{"missing collection", 404, "", false},
		{"other server", 200, `{"data":[{"id":"22","relationships":{"server":{"data":{"type":"servers","id":"4"}}}}]}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := serverMockClient(t,
				serverAPIStep{"POST " + base, `{"name":"app.test","type":"php"}`, 202, `{"data":{"id":"22"}}`},
				serverAPIStep{"GET /api/orgs/test/sites/22?include=tags", "", 200, `{"data":{"id":"22","attributes":{"status":"creating"}}}`},
				serverAPIStep{"GET " + base + "?include=server,tags", "", tc.code, tc.reply},
			)
			r := &siteResource{client: c}
			resp := serverCreate(t, r, cfg)
			if resp.Diagnostics.HasError() == tc.retryable || (resp.Diagnostics.WarningsCount() > 0) != tc.retryable {
				t.Fatalf("incorrect membership error classification: %v", resp.Diagnostics)
			}
			if tc.retryable {
				want := serverPlan(t, r, strings.Replace(cfg, "{", `{"id":22,`, 1))
				if !resp.State.Raw.Equal(want.Raw) {
					t.Error("interrupted membership check lost the accepted ID")
				}
			}
		})
	}
}
