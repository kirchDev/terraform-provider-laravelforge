package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteHeartbeatLifecycle(t *testing.T) {
	const base = "/api/orgs/test/servers/3/sites/9/heartbeats"
	const item = base + "/13"
	const custom = `"name":"test","grace_period":1,"frequency":-1,"custom_frequency":"0 * * * *"`
	const preset = `"name":"fixed","grace_period":60,"frequency":312480`
	const parents = `{"organization":"test","server_id":3,"site_id":9,`
	const response = `{"data":{"type":"heartbeats","id":"13","attributes":{` + custom + `,"status":null,"ping_url":"private-url"}}}`
	const changed = `{"data":{"type":"heartbeats","id":"13","attributes":{` + preset + `,"status":"beating","custom_frequency":null,"ping_url":null}}}`
	c := serverMockClient(t,
		serverAPIStep{"POST " + base, "{" + custom + "}", 200, response},
		serverAPIStep{"GET " + item, "", 200, response},
		serverAPIStep{"GET " + item, "", 200, response},
		serverAPIStep{"PUT " + item, "{" + preset + "}", 200, changed},
		serverAPIStep{"GET " + item, "", 200, changed},
		serverAPIStep{"GET " + item, "", 200, changed},
		serverAPIStep{"DELETE " + item, "", 204, ""},
		serverAPIStep{"GET " + item, "", 404, ""},
	)
	r := NewSiteHeartbeatResource().(*siteHeartbeatResource)
	processResourceClient(t, r, c)
	checkServerDiags(t, processValidate(t, r, parents+custom+"}"))
	created := serverCreate(t, r, parents+custom+"}")
	checkServerDiags(t, created.Diagnostics)
	data := configuredDataRead(t, NewSiteHeartbeatDataSource(), c, parents+`"id":13}`)
	if !created.State.Schema.GetAttributes()["ping_url"].IsSensitive() || !data.Schema.GetAttributes()["ping_url"].IsSensitive() {
		t.Fatal("heartbeat ping URL is not marked sensitive")
	}
	if !data.Raw.Equal(created.State.Raw) {
		t.Error("heartbeat data source did not return the same values")
	}
	checkProcessState(t, data, map[string]attr.Value{"ping_url": types.StringValue("private-url"), "status": types.StringNull(), "custom_frequency": types.StringValue("0 * * * *")})
	checkServerDiags(t, processValidate(t, r, parents+preset+"}"))
	updated := serverUpdate(t, r, created.State, parents+`"id":13,`+preset+"}")
	checkServerDiags(t, updated.Diagnostics)
	checkProcessState(t, updated.State, map[string]attr.Value{"ping_url": types.StringNull(), "custom_frequency": types.StringNull(), "status": types.StringValue("beating")})
	imported := serverImport(t, r, "test/3/9/13")
	if !imported.Raw.Equal(updated.State.Raw) {
		t.Error("heartbeat import failed to restore state")
	}
	processDelete(t, r, imported)
	if !processRefresh(t, r, imported).Raw.IsNull() {
		t.Error("missing heartbeat retained in state")
	}
}

func TestSiteHeartbeatConfiguration(t *testing.T) {
	r := NewSiteHeartbeatResource()
	for _, input := range []string{
		`{"frequency":-1}`, `{"frequency":2}`, `{"frequency":1,"custom_frequency":"* * * * *"}`, `{"frequency":-1,"custom_frequency":" "}`, `{"grace_period":3}`, `{"name":" "}`,
	} {
		if !processValidate(t, r, input).HasError() {
			t.Errorf("accepted invalid heartbeat %s", input)
		}
	}
}
