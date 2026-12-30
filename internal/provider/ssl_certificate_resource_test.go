package provider

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const testCertificatePath = testForgeSitePath + "/domains/33/certificates"
const testCertificateFields = `{"organization":"test","server_id":11,"site_id":22,"domain_id":33,`

func certificateTestModel(t *testing.T, fields string) sslCertificateResourceModel {
	t.Helper()
	var cfg sslCertificateResourceModel
	checkServerDiags(t, serverConfig(t, &sslCertificateResource{}, testCertificateFields+fields+"}").Get(t.Context(), &cfg))
	return cfg
}

func TestSSLCertificateRequests(t *testing.T) {
	for _, test := range []struct{ name, fields, want string }{
		{"letsencrypt", `"type":"letsencrypt","letsencrypt":{"verification_method":"dns-01","key_type":"ecdsa","preferred_chain":"ISRG Root X1"}`, `{"type":"letsencrypt","letsencrypt":{"verification_method":"dns-01","key_type":"ecdsa","preferred_chain":"ISRG Root X1"}}`},
		{"old default", `"type":"new","domain":"example.test"`, `{"type":"letsencrypt"}`},
		{"old csr", `"type":"new","domain":"example.test","country":"DE","state":"NRW","city":"Bonn","organization_name":"Demo","department":"IT"`, `{"type":"csr","csr":{"domain":"example.test","country":"DE","state":"NRW","city":"Bonn","organization":"Demo","department":"IT"}}`},
		{"csr", `"type":"csr","csr":{"domain":"example.test","sans":"one.test,two.test","organization":"Demo"}`, `{"type":"csr","csr":{"domain":"example.test","sans":"one.test,two.test","organization":"Demo"}}`},
		{"uploaded", `"type":"existing","enable":false,"existing_certificate":{"key":"pem","certificate":"chain"}`, `{"type":"existing","enable":false,"existing":{"key":"pem","certificate":"chain"}}`},
		{"old upload", `"type":"existing","key":"pem","certificate":"chain"`, `{"type":"existing","existing":{"key":"pem","certificate":"chain"}}`},
		{"write only", `"type":"existing","existing_certificate_wo":{"key":"pem","certificate":"chain"},"existing_certificate_wo_version":1`, `{"type":"existing","existing":{"key":"pem","certificate":"chain"}}`},
		{"clone", `"type":"clone","clone":{"certificate_id":777},"enable":true`, `{"type":"clone","clone":{"certificate_id":777},"enable":true}`},
		{"old clone", `"type":"clone","certificate_id":777`, `{"type":"clone","clone":{"certificate_id":777}}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, err := certificateTestModel(t, test.fields).createBody()
			if err != nil {
				t.Fatal(err)
			}
			var want map[string]any
			raw, err := json.Marshal(got)
			if err != nil || json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(test.want), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Fatal("incorrect certificate payload")
			}
		})
	}
}

func TestSSLCertificateValidationAndReplacement(t *testing.T) {
	r := &sslCertificateResource{}
	for _, invalid := range []string{
		`"type":"bad"`,
		`"type":"existing","key":"key"`,
		`"type":"existing","existing_certificate_wo":{"key":"key","certificate":"cert"}`,
		`"type":"existing","existing_certificate_wo_version":1`,
		`"type":"clone","clone":{"certificate_id":0}`,
		`"type":"clone","clone":{"certificate_id":4},"certificate_id":5`,
		`"type":"letsencrypt","csr":{"domain":"example.test"}`,
		`"type":"letsencrypt","letsencrypt":{"verification_method":"dns"}`,
		`"type":"letsencrypt","letsencrypt":{"key_type":"dsa"}`,
		`"type":"letsencrypt","letsencrypt":{"preferred_chain":"other"}`,
		`"type":"csr","csr":{"domain":"example.test"},"country":"DE"`,
	} {
		cfg := serverConfig(t, r, testCertificateFields+invalid+"}")
		var out resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: cfg}, &out)
		if !out.Diagnostics.HasError() {
			t.Error("invalid certificate config was accepted")
		}
	}
	for _, tc := range []struct {
		prior, next      string
		replace, invalid bool
	}{
		{`"type":"existing","key":"key","certificate":"cert"`, `"type":"existing","existing_certificate":{"key":"key","certificate":"cert"}`, false, false},
		{`"type":"existing","key":"key","certificate":"cert"`, `"type":"existing","existing_certificate_wo":{"key":"key","certificate":"cert"},"existing_certificate_wo_version":1`, false, false},
		{`"type":"existing","existing_certificate_wo_version":1`, `"type":"existing","existing_certificate_wo":{"key":"key","certificate":"cert"},"existing_certificate_wo_version":2`, true, false},
		{`"type":"existing","key":"key","certificate":"cert"`, `"type":"existing","key":"new-key","certificate":"cert"`, true, false},
		{`"type":"existing","existing_certificate_wo_version":1`, `"type":"existing","enable":true`, false, false},
		{`"type":"existing"`, `"type":"existing","enable":false`, false, false},
		{`"type":"new"`, `"type":"letsencrypt"`, false, false},
		{`"type":"csr","csr":{"country":"DE","domain":null}`, `"type":"csr","csr":{"country":"DE","domain":"example.test"}`, false, false},
		{`"type":"csr","csr":{"domain":"a.test","sans":"b.test"}`, `"type":"csr","csr":{"domain":"a.test"}`, true, false},
		{`"type":"letsencrypt","key_type":"rsa"`, `"type":"letsencrypt","letsencrypt":{"key_type":"ecdsa"}`, true, false},
		{`"type":"clone","certificate_id":1`, `"type":"clone","clone":{"certificate_id":2}`, true, false},
		{`"type":"csr","csr":{"domain":"a.test"}`, `"type":"csr","csr":{"domain":"a.test","sans":"b.test"}`, true, false},
		{`"type":"letsencrypt"`, `"type":"existing"`, true, true},
		{`"type":"existing"`, `"type":"existing","server_id":42`, false, true},
		{"", `"type":"clone"`, false, true},
	} {
		stateJSON := "null"
		if tc.prior != "" {
			stateJSON = testCertificateFields + tc.prior + "}"
		}
		prev := serverPlan(t, r, stateJSON)
		next := testCertificateFields + tc.next + "}"
		var out resource.ModifyPlanResponse
		r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{State: tfsdk.State(prev), Config: serverConfig(t, r, next), Plan: serverPlan(t, r, next)}, &out)
		if (len(out.RequiresReplace) > 0) != tc.replace || out.Diagnostics.HasError() != tc.invalid {
			t.Errorf("prior %s, next %s: replacement %v, diagnostics %v", tc.prior, tc.next, out.RequiresReplace, out.Diagnostics)
		}
	}
}

func TestSSLCertificateStateUpgrade(t *testing.T) {
	ctx := t.Context()
	r := &sslCertificateResource{}
	handler := r.UpgradeState(ctx)[0]
	var schema resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &schema)
	if schema.Schema.Version != 1 {
		t.Fatal("missing SSL state version")
	}
	for _, test := range []struct{ old, kind string }{
		{`"type":"new","domain":"example.test","country":"DE","organization_name":"Example"`, "csr"},
		{`"type":"new","domain":""`, "letsencrypt"},
		{`"type":"clone","certificate_id":555`, "clone"},
		{`"type":"existing","key":"mock-key","certificate":"mock-chain"`, "existing"},
	} {
		t.Run(test.kind, func(t *testing.T) {
			previous := testCertificateFields + `"id":44,"active":true,"request_status":"created","status":"installed",` + test.old + `}`
			raw, err := tftypes.ValueFromJSONWithOpts([]byte(previous), handler.PriorSchema.Type().TerraformType(ctx), tftypes.ValueFromJSONOpts{})
			if err != nil {
				t.Fatal(err)
			}
			out := resource.UpgradeStateResponse{State: tfsdk.State{Schema: schema.Schema}}
			handler.StateUpgrader(ctx, resource.UpgradeStateRequest{State: &tfsdk.State{Schema: *handler.PriorSchema, Raw: raw}}, &out)
			checkServerDiags(t, out.Diagnostics)
			var m sslCertificateResourceModel
			checkServerDiags(t, out.State.Get(ctx, &m))
			legacy := certificateTestModel(t, test.old)
			if !m.Type.Equal(legacy.Type) || m.kind() != test.kind || m.ID.ValueInt64() != 44 || !m.Active.ValueBool() ||
				!m.Key.Equal(legacy.Key) || !m.Certificate.Equal(legacy.Certificate) || !m.CertificateID.Equal(legacy.CertificateID) ||
				!m.Country.Equal(legacy.Country) || !m.OrganizationName.Equal(legacy.OrganizationName) ||
				!m.ExistingCertificate.IsNull() || !m.ExistingCertificateWO.IsNull() || !m.CSR.IsNull() || !m.Clone.IsNull() {
				t.Fatal("upgrade changed the legacy inputs, scope or status")
			}
			if !reflect.DeepEqual(legacy.options(), m.options()) || legacy.replacementField(m) != "" {
				t.Fatal("equivalent v0 options changed on migration")
			}
		})
	}
}

func TestSSLCertificateLifecycle(t *testing.T) {
	const endpoint = testCertificatePath + "/44"
	const inactive = `{"data":{"id":"44","attributes":{"type":"existing","active":false,"request_status":"created","status":"installed","updated_at":"now"}}}`
	const active = `{"data":{"id":"44","attributes":{"type":"existing","active":true,"status":"installed"}}}`
	const create = testCertificateFields + `"type":"existing","enable":false,"existing_certificate_wo_version":1`
	c := serverMockClient(t,
		serverAPIStep{"POST " + testCertificatePath, `{"type":"existing","enable":false,"existing":{"key":"test-private-key","certificate":"test-chain"}}`, 202, `{"data":{"id":"44"}}`},
		serverAPIStep{"GET " + endpoint, "", 200, inactive},
		serverAPIStep{"GET " + endpoint, "", 200, inactive},
		serverAPIStep{"POST " + endpoint + "/actions", `{"action":"enable"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, active},
		serverAPIStep{"GET " + endpoint, "", 200, active},
		serverAPIStep{"POST " + endpoint + "/actions", `{"action":"disable"}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, inactive},
		serverAPIStep{"GET " + endpoint, "", 200, inactive},
		serverAPIStep{"DELETE " + endpoint, "", 202, ""},
		serverAPIStep{"GET " + endpoint, "", 404, ""},
		serverAPIStep{"GET " + endpoint, "", 404, ""},
	)
	r := &sslCertificateResource{client: c}
	created := serverCreate(t, r, create+"}", create+`,"existing_certificate_wo":{"key":"test-private-key","certificate":"test-chain"}}`)
	checkServerDiags(t, created.Diagnostics)
	if strings.Contains(created.State.Raw.String(), "test-private-key") || strings.Contains(created.State.Raw.String(), "test-chain") {
		t.Fatal("write-only upload in state")
	}
	update := serverUpdate(t, r, created.State, strings.Replace(create, "false", "true", 1)+`,"id":44}`)
	checkServerDiags(t, update.Diagnostics)
	var cert sslCertificateResourceModel
	checkServerDiags(t, update.State.Get(t.Context(), &cert))
	if !cert.Active.ValueBool() || !cert.Enable.ValueBool() {
		t.Fatal("certificate was not enabled")
	}
	disabled := serverUpdate(t, r, update.State, create+`,"id":44}`)
	checkServerDiags(t, disabled.Diagnostics)
	imported := serverImport(t, r, "test/11/22/33/44")
	checkServerDiags(t, imported.Get(t.Context(), &cert))
	if cert.Type.ValueString() != "existing" || !cert.Existing.ValueBool() || !cert.Enable.IsNull() || !cert.ExistingCertificateWO.IsNull() || !cert.ExistingCertificate.IsNull() || cert.UpdatedAt.ValueString() != "now" {
		t.Fatal("wrong imported certificate state")
	}
	var removed resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &removed)
	checkServerDiags(t, removed.Diagnostics)
	refreshed := resource.ReadResponse{State: imported}
	r.Read(t.Context(), resource.ReadRequest{State: imported}, &refreshed)
	checkServerDiags(t, refreshed.Diagnostics)
	if !refreshed.State.Raw.IsNull() {
		t.Fatal("missing certificate retained")
	}
}

func TestSSLCertificateDataSource(t *testing.T) {
	const domain = testForgeSitePath + "/domains/33"
	const active = `{"data":{"id":"44","attributes":{"type":"letsencrypt","active":true,"status":"installed","key_type":"rsa","verification_method":"http-01","preferred_chain":"ISRG Root X1","updated_at":"now"}}}`
	for _, tc := range []struct{ suffix, config string }{
		{"/active", `"id":null`}, {"/44", `"id":44`},
	} {
		c := serverMockClient(t,
			serverAPIStep{"GET " + testCertificatePath + tc.suffix, "", 200, active},
			serverAPIStep{"GET " + domain, "", 200, `{"data":{"id":"33","attributes":{"name":"example.test"}}}`},
		)
		data := serverDataRead(t, &sslCertificateDataSource{client: c}, testCertificateFields+tc.config+"}")
		var model sslCertificateDataSourceModel
		checkServerDiags(t, data.Get(t.Context(), &model))
		if model.ID.ValueInt64() != 44 || model.Domain.ValueString() != "example.test" || model.KeyType.ValueString() != "rsa" || model.VerificationMethod.ValueString() != "http-01" || model.PreferredChain.ValueString() != "ISRG Root X1" || model.UpdatedAt.ValueString() != "now" {
			t.Fatal("active certificate not populated")
		}
	}
}

func TestSSLCertificatePendingAndFailed(t *testing.T) {
	for _, tc := range []struct {
		status string
		failed bool
	}{{"installing", false}, {"failed", true}} {
		c := serverMockClient(t,
			serverAPIStep{"POST " + testCertificatePath, `{"type":"letsencrypt","enable":true,"letsencrypt":{"verification_method":"dns-01"}}`, 202, `{"data":{"id":"44"}}`},
			serverAPIStep{"GET " + testCertificatePath + "/44", "", 200, `{"data":{"id":"44","attributes":{"type":"letsencrypt","verification_method":"dns-01","request_status":"verifying","active":false,"status":"` + tc.status + `"}}}`},
		)
		resp := serverCreate(t, &sslCertificateResource{client: c}, testCertificateFields+`"type":"letsencrypt","enable":true,"letsencrypt":{"verification_method":"dns-01"}}`)
		if resp.Diagnostics.HasError() != tc.failed || (!tc.failed && len(resp.Diagnostics.Warnings()) == 0) {
			t.Fatal("unexpected pending or error state")
		}
		var model sslCertificateResourceModel
		checkServerDiags(t, resp.State.Get(t.Context(), &model))
		if model.ID.ValueInt64() != 44 || model.Active.ValueBool() {
			t.Fatal("certificate must retain its identity without premature activation")
		}
	}
}

func TestSSLCertificateSingularActiveEndpoint(t *testing.T) {
	c := serverMockClient(t,
		serverAPIStep{"GET " + testCertificatePath + "/active", "", 404, ""},
		serverAPIStep{"GET " + testDomainPath + "/certificate", "", 200, `{"data":{"id":"99","attributes":{"type":"existing","domain":"example.test","active":true}}}`},
	)
	state := serverDataRead(t, &sslCertificateDataSource{client: c}, testCertificateFields+`"id":null}`)
	var m sslCertificateDataSourceModel
	checkServerDiags(t, state.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 99 || !m.Active.ValueBool() {
		t.Fatal("singular endpoint returned the wrong certificate")
	}
}
func TestSSLCertificateMissingIDWarnsAgainstRetry(t *testing.T) {
	r := &sslCertificateResource{client: serverMockClient(t, serverAPIStep{"POST " + testCertificatePath, `{"type":"letsencrypt"}`, 202, ""})}
	created := serverCreate(t, r, testCertificateFields+`"type":"letsencrypt"}`)
	if !created.Diagnostics.HasError() || !created.State.Raw.IsNull() || !strings.Contains(created.Diagnostics.Errors()[0].Detail(), "import") {
		t.Fatal("creation without a certificate ID needs a recovery diagnostic")
	}
}
