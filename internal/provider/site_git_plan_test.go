package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteGitPlanUpdate(t *testing.T) {
	const connection = `"source_control_provider":"github","source_control_provider_id":3,"repository":"fixture/live","branch":"release"`
	const read = `{"data":{"type":"sites","id":"22","relationships":{"server":{"data":{"type":"servers","id":"11"}}},"attributes":{"repository":{"provider":"github","url":"fixture/live","branch":"release","status":"installed"}}}}`
	for _, tc := range []struct {
		name                                                 string
		rotate, changePublic, ignoredPublic, ignoredRevision bool
	}{
		{name: "ignored revision", ignoredRevision: true},
		{name: "ignored public key", ignoredPublic: true},
		{name: "ignored pair", ignoredPublic: true, ignoredRevision: true},
		{name: "planned revision", rotate: true},
		{name: "planned public key", changePublic: true},
		{name: "unchanged keys"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := siteGitModel{
				Organization: types.StringValue("test"), ServerID: types.Int64Value(11), SiteID: types.Int64Value(22),
				SourceControlProvider: types.StringValue("github"), SourceControlProviderID: types.Int64Value(3),
				Repository: types.StringValue("fixture/live"), Branch: types.StringValue("main"),
				PerAccountPublicKey: types.StringValue("label-A"), PerAccountPrivateKeyWOVersion: types.Int64Value(1),
			}
			prior := m
			m.Branch = types.StringValue("release")
			if tc.rotate {
				m.PerAccountPrivateKeyWOVersion = types.Int64Value(2)
			}
			if tc.changePublic {
				m.PerAccountPublicKey = types.StringValue("label-B")
			}
			keys := ""
			if tc.rotate || tc.changePublic {
				keys = `,"per_account_public_key":"` + m.PerAccountPublicKey.ValueString() + `","per_account_private_key":"fixture"`
			}
			r := &siteGitResource{client: serverMockClient(t,
				serverAPIStep{"PUT " + testForgeSitePath + "/git", "{" + connection + keys + "}", 202, ""},
				serverAPIStep{"GET /api/orgs/test/sites/22", "", 200, read},
			)}
			cfg := m
			cfg.PerAccountPrivateKeyWO = types.StringValue("fixture")
			if tc.ignoredPublic {
				cfg.PerAccountPublicKey = types.StringValue("label-B")
			}
			if tc.ignoredRevision {
				cfg.PerAccountPrivateKeyWOVersion = types.Int64Value(2)
			}
			if tc.rotate {
				cfg.SourceControlProvider, cfg.SourceControlProviderID = types.StringValue("gitlab"), types.Int64Value(4)
				cfg.Repository = types.StringValue("fixture/ignored")
			}
			want := m
			orgUpdate(t, r, tfsdk.State(orgPlan(t, r, &prior)), &m, &cfg)
			if !m.PerAccountPrivateKeyWO.IsNull() || !m.PerAccountPrivateKeyWOVersion.Equal(want.PerAccountPrivateKeyWOVersion) ||
				!m.PerAccountPublicKey.Equal(want.PerAccountPublicKey) || !m.Repository.Equal(want.Repository) ||
				!m.SourceControlProviderID.Equal(want.SourceControlProviderID) || m.Status.ValueString() != "installed" {
				t.Fatal("Git state did not match the planned connection and key revision")
			}
		})
	}
}

func TestSiteGitPlanBinding(t *testing.T) {
	const connection = `"source_control_provider":"github","repository":"fixture/live","branch":"release"}`
	const read = `{"data":{"type":"sites","id":"22","relationships":{"server":{"data":{"type":"servers","id":"11"}}},"attributes":{"repository":{"provider":"github","url":"fixture/live","branch":"release","status":"installed"}}}}`
	for _, config := range []string{
		`{"organization":"other","server_id":11,"site_id":22,`,
		`{"organization":"test","server_id":33,"site_id":22,`,
		`{"organization":"test","server_id":11,"site_id":44,`,
		`{"organization":"other","server_id":33,"site_id":44,`,
	} {
		r := &siteGitResource{client: serverMockClient(t,
			serverAPIStep{"PUT " + testForgeSitePath + "/git", "{" + connection, 202, ""},
			serverAPIStep{"GET /api/orgs/test/sites/22", "", 200, read},
		)}
		prior := tfsdk.State(serverPlan(t, r, testSiteFields+strings.Replace(connection, "release", "main", 1)))
		out := serverUpdate(t, r, prior, testSiteFields+connection, config+connection)
		checkServerDiags(t, out.Diagnostics)
		want := serverPlan(t, r, testSiteFields+`"status":"installed",`+connection)
		if !out.State.Raw.Equal(want.Raw) {
			t.Fatal("an ignored site identity must not change the binding in state")
		}
	}
}

func TestSiteGitPlanSplitKey(t *testing.T) {
	const base = testSiteFields + `"source_control_provider":"github","repository":"fixture/live","branch":"main",`
	const original = base + `"per_account_public_key":"label-A","per_account_private_key_wo_version":1}`
	const config = base + `"per_account_public_key":"label-B","per_account_private_key_wo_version":2,"per_account_private_key_wo":"do-not-submit"}`
	for _, fields := range []string{
		`"per_account_public_key":"label-B","per_account_private_key_wo_version":1`,
		`"per_account_public_key":"label-A","per_account_private_key_wo_version":2`,
		`"per_account_public_key":"label-B"`,
		`"per_account_private_key_wo_version":2`,
	} {
		r := &siteGitResource{client: serverMockClient(t)}
		prior := tfsdk.State(serverPlan(t, r, original))
		out := serverUpdate(t, r, prior, base+fields+"}", config)
		if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
			t.Fatal("a split key change must fail before writing and preserve prior state")
		}
		for _, d := range out.Diagnostics {
			if strings.Contains(d.Summary()+d.Detail(), "do-not-submit") {
				t.Fatal("private key appeared in a diagnostic")
			}
		}
	}
}

func TestSiteGitPlanStopManagingKeys(t *testing.T) {
	const base = testSiteFields + `"source_control_provider":"github","repository":"fixture/live","branch":"main"`
	r := &siteGitResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, base+`,"status":"installed","per_account_public_key":"label-A","per_account_private_key_wo_version":1}`))
	out := serverUpdate(t, r, prior, base+"}")
	checkServerDiags(t, out.Diagnostics)
	var m siteGitModel
	checkServerDiags(t, out.State.Get(t.Context(), &m))
	if !m.PerAccountPublicKey.IsNull() || !m.PerAccountPrivateKeyWOVersion.IsNull() || m.Status.ValueString() != "installed" {
		t.Fatal("removing managed key inputs must only drop their local state")
	}
}

func TestSiteGitPlanRotationTarget(t *testing.T) {
	const connection = `"source_control_provider":"github","repository":"fixture/live","branch":"main","per_account_public_key":"label-A"`
	r := &siteGitResource{client: serverMockClient(t)}
	prior := tfsdk.State(serverPlan(t, r, testSiteFields+connection+`,"per_account_private_key_wo_version":1}`))
	const rotation = connection + `,"per_account_private_key_wo_version":2`
	const config = `{"organization":"test","server_id":11,"site_id":44,` + rotation + `,"per_account_private_key_wo":"do-not-submit"}`
	out := serverUpdate(t, r, prior, testSiteFields+rotation+"}", config)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
		t.Fatal("a private key for another site must never be submitted")
	}
}
