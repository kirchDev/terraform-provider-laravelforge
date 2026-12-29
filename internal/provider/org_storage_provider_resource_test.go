package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgStorageProviderAsyncAndKeyRotation(t *testing.T) {
	const (
		base    = "/api/orgs/test/storage-providers"
		item    = base + "/12"
		initial = `{"data":{"id":"12","attributes":{"name":"Old","provider":"s3","provider_name":"Amazon S3","region":"eu-west-2","assume_role":false,"bucket":"default"}}}`
		renamed = `{"data":{"id":"12","attributes":{"name":"New","provider":"s3","provider_name":"Amazon S3","region":"eu-west-2","assume_role":false,"bucket":"default"}}}`
		role    = `{"data":{"id":"12","attributes":{"name":"New","provider":"s3","region":"eu-west-2","assume_role":true}}}`
	)
	c := orgMock(t,
		orgExchange{"POST " + base, `{"name":"Old","provider":"s3","region":"eu-west-2","access_key":"access1","secret_key":"secret1","assume_role":false}`, 201, initial},
		orgExchange{"GET " + item, "", 200, initial},
		orgExchange{"PUT " + item, `{"name":"New","provider":"s3","region":"eu-west-2","assume_role":false,"use_ec2_assumed_role":false}`, 202, ""},
		orgExchange{"GET " + item, "", 200, initial},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{"PUT " + item, `{"name":"New","provider":"s3","region":"eu-west-2","assume_role":false,"use_ec2_assumed_role":false,"access_key":"access2","secret_key":"secret2"}`, 202, ""},
		orgExchange{"GET " + item, "", 200, renamed},
		orgExchange{"PUT " + item, `{"name":"New","provider":"s3","region":"eu-west-2","assume_role":true,"use_ec2_assumed_role":true}`, 202, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"GET " + item, "", 200, role},
		orgExchange{"DELETE " + item, "", 202, ""},
		orgExchange{"GET " + item, "", 404, ""},
	)
	r := &orgStorageProviderResource{client: c}
	config := orgStorageProviderResourceModel{
		Organization: types.StringValue("test"), Name: types.StringValue("Old"), CloudProvider: types.StringValue("s3"),
		Region: types.StringValue("eu-west-2"), AssumeRole: types.BoolValue(false),
		AccessKeyWO: types.StringValue("access1"), SecretKeyWO: types.StringValue("secret1"), CredentialsWOVersion: types.Int64Value(1),
	}
	m := config
	m.AccessKeyWO, m.SecretKeyWO = types.StringNull(), types.StringNull()
	plan := orgPlan(t, r, &m)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Config: tfsdk.Config(orgPlan(t, r, &config)), Plan: plan}, &resp)
	orgCheck(t, resp.Diagnostics)
	orgCheck(t, resp.State.Get(t.Context(), &m))
	if !m.AccessKeyWO.IsNull() || !m.SecretKeyWO.IsNull() || !m.AccessKey.IsNull() || !m.SecretKey.IsNull() || m.Bucket.ValueString() != "default" {
		t.Fatal("storage provider persisted write-only keys or omitted defaults")
	}
	m.Name = types.StringValue("New")
	config.Name = m.Name
	state := orgUpdate(t, r, resp.State, &m, &config)
	if m.Name.ValueString() != "New" {
		t.Fatal("did not wait for the updated destination")
	}
	config.SecretKeyWO, config.AccessKeyWO = types.StringValue("secret2"), types.StringValue("access2")
	m.CredentialsWOVersion = types.Int64Value(2)
	config.CredentialsWOVersion = m.CredentialsWOVersion
	state = orgUpdate(t, r, state, &m, &config)
	if !m.AccessKeyWO.IsNull() || !m.SecretKeyWO.IsNull() || m.CredentialsWOVersion.ValueInt64() != 2 {
		t.Fatal("rotation should leave only the revision")
	}
	m.CredentialsWOVersion = types.Int64Null()
	m.AssumeRole = types.BoolValue(true)
	config = m
	config.Bucket = types.StringNull()
	orgUpdate(t, r, state, &m, &config)
	var imported orgStorageProviderResourceModel
	state = orgImport(t, r, "test/12", &imported)
	if !imported.CredentialsWOVersion.IsNull() || !imported.AssumeRole.ValueBool() || !imported.SecretKey.IsNull() {
		t.Fatal("import fabricated credentials or lost the assumed role")
	}
	d := orgStorageProviderDataSourceModel{ID: types.Int64Value(12), Organization: types.StringValue("test")}
	orgData(t, &orgStorageProviderDataSource{client: c}, &d)
	if !d.AssumeRole.ValueBool() {
		t.Fatal("data source lost assume_role")
	}
	orgDelete(t, r, state)
}

func TestOrgStorageProviderLegacyKeysAndValidation(t *testing.T) {
	const item = "/api/orgs/test/storage-providers/12"
	const destination = `{"data":{"id":"12","attributes":{"name":"New","provider":"custom","endpoint":"https://storage.example.org","secret_key":"ignored"}}}`
	c := orgMock(t,
		orgExchange{"PUT " + item, `{"name":"New","provider":"custom","endpoint":"https://storage.example.org"}`, 202, ""},
		orgExchange{"GET " + item, "", 200, destination},
		orgExchange{"PUT " + item, `{"name":"New","provider":"custom","endpoint":"https://storage.example.org","access_key":"new-key","secret_key":"new-secret"}`, 202, ""},
		orgExchange{"GET " + item, "", 200, destination},
		orgExchange{"PUT " + item, `{"name":"New","provider":"custom","endpoint":"https://storage.example.org","access_key":"bad-key","secret_key":"bad-secret"}`, 422, `{"error":"bad-secret"}`},
	)
	r := &orgStorageProviderResource{client: c}
	m := orgStorageProviderResourceModel{
		Organization: types.StringValue("test"), ID: types.Int64Value(12), Name: types.StringValue("Old"), CloudProvider: types.StringValue("custom"),
		Endpoint: types.StringValue("https://storage.example.org"), AccessKey: types.StringValue("old-key"), SecretKey: types.StringValue("old-secret"),
	}
	prior := tfsdk.State(orgPlan(t, r, &m))
	m.Name = types.StringValue("New")
	state := orgUpdate(t, r, prior, &m, &m)
	if m.SecretKey.ValueString() != "old-secret" {
		t.Fatal("legacy secret overwritten by refresh")
	}
	cfg := m
	cfg.AccessKey, cfg.SecretKey = types.StringNull(), types.StringNull()
	cfg.AccessKeyWO, cfg.SecretKeyWO = types.StringValue("new-key"), types.StringValue("new-secret")
	cfg.CredentialsWOVersion = types.Int64Value(1)
	m.AccessKey, m.SecretKey = types.StringNull(), types.StringNull()
	m.CredentialsWOVersion = cfg.CredentialsWOVersion
	state = orgUpdate(t, r, state, &m, &cfg)
	if !m.SecretKeyWO.IsNull() || !m.SecretKey.IsNull() {
		t.Fatal("legacy-to-write-only migration persisted a secret")
	}
	cfg.AccessKeyWO, cfg.SecretKeyWO = types.StringValue("bad-key"), types.StringValue("bad-secret")
	cfg.CredentialsWOVersion = types.Int64Value(2)
	m.CredentialsWOVersion = cfg.CredentialsWOVersion
	update := resource.UpdateResponse{State: state}
	r.Update(t.Context(), resource.UpdateRequest{Config: tfsdk.Config(orgPlan(t, r, &cfg)), State: state, Plan: orgPlan(t, r, &m)}, &update)
	if !update.Diagnostics.HasError() || strings.Contains(update.Diagnostics.Errors()[0].Detail(), "bad-secret") {
		t.Fatal("Forge rejection must produce a safe diagnostic")
	}
	for _, invalid := range []orgStorageProviderResourceModel{
		{AccessKeyWO: types.StringValue("one-key-only")},
		{AccessKeyWO: types.StringValue("one"), SecretKeyWO: types.StringValue("two"), CredentialsWOVersion: types.Int64Value(0)},
		{AccessKey: types.StringValue("a"), SecretKeyWO: types.StringValue("b"), AccessKeyWO: types.StringValue("c"), CredentialsWOVersion: types.Int64Value(1)},
		{Endpoint: types.StringValue("https://user:pw@example.org")},
		{CloudProvider: types.StringValue("unsupported")},
	} {
		var validation resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: tfsdk.Config(orgPlan(t, r, &invalid))}, &validation)
		if !validation.Diagnostics.HasError() {
			t.Fatal("invalid credentials or configuration accepted")
		}
	}
}

func TestOrgStorageProviderReadFailureKeepsID(t *testing.T) {
	c := orgMock(t,
		orgExchange{"POST /api/orgs/test/storage-providers", `{"name":"Backups","provider":"s3","region":"eu-west-2","access_key":"access","secret_key":"secret"}`, 201, `{"data":{"id":"3"}}`},
		orgExchange{"GET /api/orgs/test/storage-providers/3", "", 403, ""},
	)
	r := &orgStorageProviderResource{client: c}
	m := orgStorageProviderResourceModel{
		Organization: types.StringValue("test"), Name: types.StringValue("Backups"), CloudProvider: types.StringValue("s3"),
		Region: types.StringValue("eu-west-2"), AccessKeyWO: types.StringValue("access"), SecretKeyWO: types.StringValue("secret"),
		CredentialsWOVersion: types.Int64Value(1),
	}
	config := tfsdk.Config(orgPlan(t, r, &m))
	m.AccessKeyWO, m.SecretKeyWO = types.StringNull(), types.StringNull()
	plan := orgPlan(t, r, &m)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Config: config, Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("missing read error")
	}
	orgCheck(t, resp.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 3 || !m.SecretKeyWO.IsNull() || !m.AccessKeyWO.IsNull() {
		t.Fatal("partial create must preserve the identity without saving write-only secrets")
	}
}

func TestOrgStorageProviderClearDefaultsAfterImport(t *testing.T) {
	const item = "/api/orgs/test/storage-providers/13"
	c := orgMock(t,
		orgExchange{"GET " + item, "", 200, `{"data":{"id":"13","attributes":{"name":"Old","provider":"s3","bucket":"old-bucket","directory":"backups","assume_role":true}}}`},
		orgExchange{"PUT " + item, `{"name":"Renamed","provider":"s3","assume_role":true,"use_ec2_assumed_role":true}`, 202, ""},
		orgExchange{"GET " + item, "", 200, `{"data":{"id":"13","attributes":{"name":"Renamed","provider":"s3","bucket":"old-bucket","directory":"backups","assume_role":false}}}`},
		orgExchange{"GET " + item, "", 200, `{"data":{"id":"13","attributes":{"name":"Renamed","provider":"s3","bucket":"old-bucket","directory":"backups","assume_role":true}}}`},
		orgExchange{"PUT " + item, `{"name":"Renamed","provider":"s3","bucket":null,"directory":null,"assume_role":true,"use_ec2_assumed_role":true}`, 202, ""},
		orgExchange{"GET " + item, "", 200, `{"data":{"id":"13","attributes":{"name":"Renamed","provider":"s3","bucket":null,"directory":null,"assume_role":true}}}`},
	)
	r := &orgStorageProviderResource{client: c}
	var m orgStorageProviderResourceModel
	state := orgImport(t, r, "test/13", &m)
	m.Name = types.StringValue("Renamed")
	cfg := orgStorageProviderResourceModel{Organization: m.Organization, Name: m.Name, CloudProvider: m.CloudProvider}
	state = orgUpdate(t, r, state, &m, &cfg)
	if !m.AssumeRole.ValueBool() || m.Bucket.ValueString() != "old-bucket" || m.Directory.ValueString() != "backups" {
		t.Fatal("rename lost the imported storage defaults")
	}
	cfg.Bucket, cfg.Directory = types.StringValue(""), types.StringValue("")
	m.Bucket, m.Directory = cfg.Bucket, cfg.Directory
	orgUpdate(t, r, state, &m, &cfg)
	if !m.Bucket.Equal(cfg.Bucket) || !m.Directory.Equal(cfg.Directory) || !m.AssumeRole.ValueBool() {
		t.Fatal("explicitly cleared defaults did not converge")
	}
}

func TestOrgStorageProviderUnknownCredentials(t *testing.T) {
	r := &orgStorageProviderResource{client: orgMock(t)}
	m := orgStorageProviderResourceModel{
		Organization: types.StringValue("test"), Name: types.StringValue("Store"), CloudProvider: types.StringValue("s3"),
		AccessKeyWO: types.StringUnknown(), SecretKeyWO: types.StringUnknown(), CredentialsWOVersion: types.Int64Value(1),
	}
	cfg := tfsdk.Config(orgPlan(t, r, &m))
	var validation resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: cfg}, &validation)
	orgCheck(t, validation.Diagnostics)
	m.AccessKeyWO, m.SecretKeyWO = types.StringNull(), types.StringNull()
	plan := orgPlan(t, r, &m)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Config: cfg, Plan: plan}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("unresolved credentials must never produce a storage write")
	}
}
