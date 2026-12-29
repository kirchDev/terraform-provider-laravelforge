package provider

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// Feed the protocol a raw v0 state (or a real import), then refresh and plan.
// The fixtures have no nested computed attributes: like Terraform, carry over
// the prior value for unconfigured top-level computed attributes.
type upgradeFixture struct {
	resource, endpoint, attributes, state, importID string
	skipRefresh                                     bool
}

func checkProtocolDiagnostics(t *testing.T, diags []*tfprotov6.Diagnostic) {
	t.Helper()
	for _, d := range diags {
		if d.Severity == tfprotov6.DiagnosticSeverityError {
			t.Fatalf("%s: %s", d.Summary, d.Detail)
		}
	}
}

func (f upgradeFixture) check(t *testing.T, config, action string) {
	t.Helper()
	ctx := t.Context()
	name := "laravelforge_" + f.resource
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if f.skipRefresh || req.Method != "GET" || req.URL.Path != f.endpoint {
			t.Errorf("unexpected migration request %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		kind := map[string]string{
			"scheduled_job":   "scheduledJobs",
			"site_reverb":     "reverbIntegrations",
			"ssl_certificate": "certificates",
		}[f.resource]
		if kind == "" {
			t.Errorf("missing Forge resource type for %s", f.resource)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_, _ = fmt.Fprintf(w, `{"data":{"type":%q,"id":"44","attributes":%s}}`, kind, f.attributes)
	}))
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	schema, err := server.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, schema.Diagnostics)
	rs := schema.ResourceSchemas[name]
	typ := rs.ValueType()
	decode := func(dv *tfprotov6.DynamicValue) tftypes.Value {
		t.Helper()
		value, err := dv.Unmarshal(typ)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	attrs := func(value tftypes.Value) map[string]tftypes.Value {
		t.Helper()
		var fields map[string]tftypes.Value
		if err := value.As(&fields); err != nil {
			t.Fatal(err)
		}
		return fields
	}
	configured, err := server.ConfigureProvider(ctx, &tfprotov6.ConfigureProviderRequest{
		TerraformVersion: "1.11.0", Config: &tfprotov6.DynamicValue{JSON: []byte("{}")},
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, configured.Diagnostics)
	readRequest := &tfprotov6.ReadResourceRequest{TypeName: name}
	if f.importID != "" {
		imported, err := server.ImportResourceState(ctx, &tfprotov6.ImportResourceStateRequest{TypeName: name, ID: f.importID})
		if err != nil {
			t.Fatal(err)
		}
		checkProtocolDiagnostics(t, imported.Diagnostics)
		if len(imported.ImportedResources) != 1 {
			t.Fatal("expected a single imported certificate")
		}
		i := imported.ImportedResources[0]
		readRequest.CurrentState, readRequest.Private = i.State, i.Private
	} else {
		upgraded, err := server.UpgradeResourceState(ctx, &tfprotov6.UpgradeResourceStateRequest{TypeName: name, Version: 0, RawState: &tfprotov6.RawState{JSON: []byte(f.state)}})
		if err != nil {
			t.Fatal(err)
		}
		checkProtocolDiagnostics(t, upgraded.Diagnostics)
		readRequest.CurrentState = upgraded.UpgradedState
	}
	read := &tfprotov6.ReadResourceResponse{NewState: readRequest.CurrentState, Private: readRequest.Private}
	if !f.skipRefresh {
		read, err = server.ReadResource(ctx, readRequest)
		if err != nil {
			t.Fatal(err)
		}
		checkProtocolDiagnostics(t, read.Diagnostics)
	}
	prior := decode(read.NewState)
	if prior.IsNull() {
		t.Fatal("lost prior state during refresh")
	}
	cfg := &tfprotov6.DynamicValue{JSON: []byte(config)}
	valid, err := server.ValidateResourceConfig(ctx, &tfprotov6.ValidateResourceConfigRequest{TypeName: name, Config: cfg, ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: true}})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, valid.Diagnostics)
	before, proposed := attrs(prior), attrs(decode(cfg))
	for _, a := range rs.Block.Attributes {
		if a.Computed && proposed[a.Name].IsNull() {
			proposed[a.Name] = before[a.Name]
		}
	}
	newState, err := tfprotov6.NewDynamicValue(typ, tftypes.NewValue(typ, proposed))
	if err != nil {
		t.Fatal(err)
	}
	plan, err := server.PlanResourceChange(ctx, &tfprotov6.PlanResourceChangeRequest{
		TypeName: name, PriorState: read.NewState, ProposedNewState: &newState, Config: cfg, PriorPrivate: read.Private,
	})
	if err != nil {
		t.Fatal(err)
	}
	if action == "guard" {
		for _, d := range plan.Diagnostics {
			if d.Severity == tfprotov6.DiagnosticSeverityError && d.Summary == "Unknown certificate origin" {
				return
			}
		}
		t.Fatal("expected an explicit clone decision before planning")
	}
	checkProtocolDiagnostics(t, plan.Diagnostics)
	planned := decode(plan.PlannedState)
	got := "no-op"
	if !planned.Equal(prior) {
		got = "update"
	}
	after := attrs(planned)
	for _, p := range plan.RequiresReplace {
		k := fmt.Sprint(p.Steps()[0])
		if !before[k].Equal(after[k]) {
			got = "replace"
		}
	}
	if got != action {
		t.Fatalf("expected %s, got %s, replacement paths %v", action, got, plan.RequiresReplace)
	}
	if action != "update" {
		return
	}
	applied, err := server.ApplyResourceChange(ctx, &tfprotov6.ApplyResourceChangeRequest{
		TypeName: name, PriorState: read.NewState, PlannedState: plan.PlannedState, Config: cfg, PlannedPrivate: plan.PlannedPrivate,
	})
	if err != nil {
		t.Fatal(err)
	}
	checkProtocolDiagnostics(t, applied.Diagnostics)
	result := attrs(decode(applied.NewState))
	if !result["id"].Equal(before["id"]) {
		t.Fatal("migration changed the remote ID")
	}
	for k, v := range after {
		if v.IsKnown() && !result[k].Equal(v) {
			t.Errorf("migration changed planned attribute %s", k)
		}
	}
}

func TestSSLCertificateUpgradePlan(t *testing.T) {
	for _, tc := range []struct{ label, kind, status, legacy, nested string }{
		{"existing", "existing", "installed", `"type":"existing","key":"fixture","certificate":"chain"`, `"type":"existing","existing_certificate":{"key":"fixture","certificate":"chain"}`},
		{"failed", "existing", "failed", `"type":"existing","key":"fixture","certificate":"chain"`, `"type":"existing","existing_certificate":{"key":"fixture","certificate":"chain"}`},
		{"csr", "csr", "installing", `"type":"new","country":"DE","domain":"example.test","organization_name":"Demo"`, `"type":"csr","csr":{"country":"DE","domain":"example.test","organization":"Demo"}`},
		{"letsencrypt", "letsencrypt", "installed", `"type":"new"`, `"type":"letsencrypt"`},
		{"clone", "existing", "installed", `"type":"clone","certificate_id":777`, `"type":"clone","clone":{"certificate_id":777}`},
	} {
		f := upgradeFixture{resource: "ssl_certificate", endpoint: testCertificatePath + "/44", attributes: fmt.Sprintf(`{"type":%q,"status":%q,"active":false}`, tc.kind, tc.status), state: testCertificateFields + `"id":44,` + tc.legacy + "}"}
		t.Run(tc.label+"/legacy", func(t *testing.T) { f.check(t, testCertificateFields+tc.legacy+"}", "no-op") })
		t.Run(tc.label+"/nested", func(t *testing.T) { f.check(t, testCertificateFields+tc.nested+"}", "update") })
	}
	t.Run("restore erased CSR domain", func(t *testing.T) {
		upgradeFixture{resource: "ssl_certificate", endpoint: testCertificatePath + "/44", attributes: `{"type":"csr","status":"installed","active":true}`, state: testCertificateFields + `"id":44,"type":"new","domain":"","country":"DE"}`}.check(t, testCertificateFields+`"type":"new","domain":"example.test","country":"DE"}`, "update")
	})
}

func TestJobAndIntegrationUpgradePlan(t *testing.T) {
	const job = `{"organization":"test","server_id":11,"frequency":"nightly","user":"forge",`
	const reverb = `{"organization":"test","server_id":11,"site_id":44,"port":"08080","host":"WS.Example.test","connections":1000`
	for _, tc := range []struct{ label, config, command, action string }{
		{"heredoc", `"command":"php artisan schedule:run\n"`, "php artisan schedule:run", "no-op"},
		{"spaces", `"command":"php artisan schedule:run "`, "php artisan schedule:run", "no-op"},
		{"legacy preset", `"command":"run","cron":"0 1 * * *"`, "run", "no-op"},
		{"actual command drift", `"command":"run"`, "run changed", "replace"},
		{"escaped space", `"command":"run\\ "`, `run\`, "replace"},
	} {
		t.Run(tc.label, func(t *testing.T) {
			upgradeFixture{resource: "scheduled_job", endpoint: "/api/orgs/test/servers/11/scheduled-jobs/44",
				attributes: fmt.Sprintf(`{"name":"Scheduled Job","command":%q,"status":"installed","user":"forge","frequency":"Nightly","cron":"0 0 * * *"}`, tc.command),
				state:      job + `"id":44,` + tc.config + "}"}.check(t, job+tc.config+"}", tc.action)
		})
	}
	for _, tc := range []struct{ host, action string }{{"ws.example.test", "no-op"}, {"different.example.test", "replace"}} {
		t.Run(tc.host, func(t *testing.T) {
			upgradeFixture{resource: "site_reverb", endpoint: "/api/orgs/test/servers/11/sites/44/integrations/reverb",
				attributes: fmt.Sprintf(`{"enabled":"true","reverb_installed":true,"host":%q,"port":8080,"connections":1000}`, tc.host), state: reverb + `,"enabled":"true","reverb_installed":true}`}.check(t, reverb+"}", tc.action)
		})
	}
}
func TestSSLCertificateUnknownOrigin(t *testing.T) {
	const scope = testCertificateFields + `"type":"clone","clone":{"certificate_id":777}`
	const adopt = `,"clone_transition":{"certificate_id":44,"action":"adopt"}}`
	const replace = `,"clone_transition":{"certificate_id":44,"action":"replace"}}`
	const legacy = testCertificateFields + `"id":44,"type":null,"active":false,"existing":true}`
	const importID = "test/11/22/33/44"
	for _, tc := range []struct {
		label, raw, id, cfg, action string
		skipRefresh                 bool
	}{
		{"v0 import", legacy, "", scope + "}", "guard", false},
		{"v0 without refresh", legacy, "", scope + "}", "guard", true},
		{"v0 adoption", legacy, "", scope + adopt, "update", true},
		{"import first plan", "", importID, scope + "}", "guard", false},
		{"wrong target", "", importID, scope + `,"clone_transition":{"certificate_id":45,"action":"adopt"}}`, "guard", false},
		{"adopt", "", importID, scope + adopt, "update", false},
		{"replace", "", importID, scope + replace, "replace", false},
		{"known source", "", importID + "/clone/777", scope + "}", "no-op", false},
		{"different source", "", importID + "/clone/123", scope + "}", "replace", false},
		{"legacy subject change", testCertificateFields + `"type":"new","id":44,"domain":"example.test"}`, "", testCertificateFields + `"type":"new","domain":"example.test","country":"DE"}`, "replace", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			upgradeFixture{resource: "ssl_certificate", endpoint: testCertificatePath + "/44", attributes: `{"type":"existing","status":"failed","active":false}`,
				state: tc.raw, importID: tc.id, skipRefresh: tc.skipRefresh}.check(t, tc.cfg, tc.action)
		})
	}
}
