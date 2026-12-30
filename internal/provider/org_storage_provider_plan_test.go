package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgStorageProviderPlanDestination(t *testing.T) {
	const item = "/api/orgs/test/storage-providers/12"
	const observed = `{"data":{"type":"storageProviders","id":"12","attributes":{"name":"New","provider":"s3","bucket":"live","directory":null,"region":"eu-west-2","assume_role":true}}}`
	r := &orgStorageProviderResource{client: orgMock(t,
		orgExchange{"PUT " + item, `{"name":"New","provider":"s3","bucket":"live","directory":null,"region":"eu-west-2","assume_role":true,"use_ec2_assumed_role":true}`, 202, ""},
		orgExchange{"GET " + item, "", 200, observed},
	)}
	m := orgStorageProviderResourceModel{
		Organization: types.StringValue("test"), ID: types.Int64Value(12),
		Name: types.StringValue("Old"), CloudProvider: types.StringValue("s3"),
		Region: types.StringValue("eu-west-2"), Bucket: types.StringValue("live"),
		Directory: types.StringValue("old"), AssumeRole: types.BoolValue(true),
	}
	prior := tfsdk.State(orgPlan(t, r, &m))
	m.Name, m.Directory = types.StringValue("New"), types.StringValue("")
	cfg := m
	cfg.CloudProvider, cfg.Region = types.StringValue("spaces"), types.StringValue("other")
	cfg.Bucket, cfg.AssumeRole = types.StringValue("ignored"), types.BoolValue(false)
	orgUpdate(t, r, prior, &m, &cfg)
	if m.Bucket.ValueString() != "live" || !m.AssumeRole.ValueBool() || !m.Directory.Equal(cfg.Directory) {
		t.Fatal("confirmation did not preserve the planned destination and explicit clear")
	}
}

func TestOrgStorageProviderPlanKeys(t *testing.T) {
	const item = "/api/orgs/test/storage-providers/12"
	const observed = `{"data":{"type":"storageProviders","id":"12","attributes":{"name":"New","provider":"custom","endpoint":"https://live.invalid","bucket":"default"}}}`
	for _, tc := range []struct {
		name                    string
		legacy, rotate, partial bool
		keys                    string
	}{
		{name: "ignored revision"},
		{name: "ignored stored keys", legacy: true},
		{name: "one stored key changed", legacy: true, partial: true, keys: `,"access_key":"next-A","secret_key":"stored-B"`},
		{name: "planned rotation", rotate: true, keys: `,"access_key":"fixture-A","secret_key":"fixture-B"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &orgStorageProviderResource{client: orgMock(t,
				orgExchange{"PUT " + item, `{"name":"New","provider":"custom","endpoint":"https://live.invalid"` + tc.keys + "}", 202, ""},
				orgExchange{"GET " + item, "", 200, observed},
			)}
			m := orgStorageProviderResourceModel{
				Organization: types.StringValue("test"), ID: types.Int64Value(12),
				Name: types.StringValue("Old"), CloudProvider: types.StringValue("custom"),
				Endpoint: types.StringValue("https://live.invalid"), Bucket: types.StringValue("default"),
			}
			if tc.legacy {
				m.AccessKey, m.SecretKey = types.StringValue("stored-A"), types.StringValue("stored-B")
			} else {
				m.CredentialsWOVersion = types.Int64Value(1)
			}
			prior := tfsdk.State(orgPlan(t, r, &m))
			m.Name = types.StringValue("New")
			cfg := m
			cfg.Bucket = types.StringNull() // Do not turn the computed bucket into an override.
			if tc.legacy {
				cfg.AccessKey, cfg.SecretKey = types.StringValue("ignored-A"), types.StringValue("ignored-B")
				if tc.partial {
					m.AccessKey = types.StringValue("next-A")
					cfg.AccessKey = m.AccessKey
				}
			} else {
				cfg.AccessKeyWO, cfg.SecretKeyWO = types.StringValue("fixture-A"), types.StringValue("fixture-B")
				cfg.CredentialsWOVersion = types.Int64Value(2)
				if tc.rotate {
					m.CredentialsWOVersion = cfg.CredentialsWOVersion
					cfg.Endpoint = types.StringValue("https://ignored.invalid")
				}
			}
			want := m
			orgUpdate(t, r, prior, &m, &cfg)
			if !m.CredentialsWOVersion.Equal(want.CredentialsWOVersion) || !m.AccessKeyWO.IsNull() || !m.SecretKeyWO.IsNull() ||
				!m.AccessKey.Equal(want.AccessKey) || !m.SecretKey.Equal(want.SecretKey) {
				t.Fatal("unexpected storage credential state")
			}
		})
	}
}

func TestOrgStorageProviderPlanRotationTarget(t *testing.T) {
	const fields = `"id":12,"name":"Backup","cloud_provider":"s3","region":"eu-west-2",`
	const priorFields = `{"organization":"test",` + fields
	r := &orgStorageProviderResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, priorFields+`"credentials_wo_version":1}`))
	const plan = priorFields + `"credentials_wo_version":2}`
	const config = `{"organization":"other",` + fields + `"credentials_wo_version":2,"access_key_wo":"fixture-A","secret_key_wo":"fixture-B"}`
	out := serverUpdate(t, r, prior, plan, config)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
		t.Fatal("write-only keys for another organization must never be submitted")
	}
}

func TestOrgStorageProviderPlanStopManagingKeys(t *testing.T) {
	const base = `{"organization":"test","id":12,"name":"Backup","cloud_provider":"s3"`
	r := &orgStorageProviderResource{client: serverMockClient(t)}
	for _, keys := range []string{`"credentials_wo_version":1`, `"access_key":"stored-A","secret_key":"stored-B"`} {
		prior := tfsdk.State(serverPlan(t, r, base+`,"bucket":"default",`+keys+"}"))
		out := serverUpdate(t, r, prior, base+"}")
		checkServerDiags(t, out.Diagnostics)
		if !out.State.Raw.Equal(serverPlan(t, r, base+`,"bucket":"default"}`).Raw) {
			t.Fatal("removing credentials must leave the imported destination intact")
		}
	}
}

func TestOrgStorageProviderPlanInvalidEndpoint(t *testing.T) {
	const base = `{"organization":"test","id":12,"name":"Backup","cloud_provider":"custom","credentials_wo_version":1,`
	r := &orgStorageProviderResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, base+`"endpoint":"https://live.invalid"}`))
	out := serverUpdate(t, r, prior, base+`"endpoint":"file:///invalid"}`, base+`"endpoint":"https://ignored.invalid","access_key_wo":"fixture-A","secret_key_wo":"fixture-B"}`)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) || out.Diagnostics.Errors()[0].Summary() != "Invalid storage endpoint" {
		t.Fatal("validate the final endpoint even when the key revision is unchanged")
	}
}
