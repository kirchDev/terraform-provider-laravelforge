package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func TestFirewallRuleAsync(t *testing.T) {
	const path = "/api/orgs/test/servers/3/firewall-rules"
	const attrs = `{"name":"web","type":"allow","port":"443","ip_address":"192.0.2.2,192.0.2.1","status":"installed"}`
	const reply = `{"data":{"id":"37","attributes":` + attrs + `}}`
	const read = "GET " + path + "/37"
	c := serverMockClient(t,
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"2","attributes":` + attrs + `}]}`},
		serverAPIStep{"POST " + path, `{"type":"allow","name":"web","port":"443","ip_address":"192.0.2.1, 192.0.2.2"}`, 202, ""},
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"2","attributes":` + attrs + `},{"id":"32","attributes":{"name":"web","type":"allow","port":"8080"}},{"id":"37","attributes":` + attrs + `}]}`},
		serverAPIStep{read, "", 404, ""},
		serverAPIStep{read, "", 200, reply},
		serverAPIStep{read, "", 200, reply},
		serverAPIStep{read, "", 200, reply},
		serverAPIStep{"DELETE " + path + "/37", "", 202, ""},
		serverAPIStep{read, "", 404, ""},
	)
	r := &firewallRuleResource{client: c}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"name":"web","type":"allow","port":"443","ip_address":"192.0.2.1, 192.0.2.2"}`)
	checkServerDiags(t, created.Diagnostics)
	var m firewallRuleResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 37 || m.IPAddress.ValueString() != "192.0.2.1, 192.0.2.2" {
		t.Fatal("expected new ID and preserved address formatting")
	}
	imported := serverImport(t, r, "test/3/37")
	data := serverDataRead(t, &firewallRuleDataSource{client: c}, `{"organization":"test","server_id":3,"id":37}`)
	if !data.Raw.Equal(imported.Raw) {
		t.Fatal("firewall import and read disagree")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: created.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestFirewallRuleValidation(t *testing.T) {
	r := &firewallRuleResource{}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, `{"organization":"test","server_id":3,"name":"web","type":"unsupported"}`)}, &resp)
	if !resp.Diagnostics.HasError() {
		t.Fatal("invalid rule type accepted")
	}
}
