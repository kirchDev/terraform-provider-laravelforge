package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

func TestMonitorLifecycle(t *testing.T) {
	const path = "/api/orgs/test/servers/3/monitors"
	const attrs = `{"type":"cpu_load","operator":"gte","threshold":2.5,"notify":"ops@example.com","status":"installed","state":"OK","minutes":null,"state_changed_at":null}`
	const reply = `{"data":{"id":"16","attributes":` + attrs + `}}`
	read := serverAPIStep{"GET " + path + "/16", "", 200, reply}
	c := serverMockClient(t,
		serverAPIStep{"POST " + path, `{"type":"cpu_load","operator":"gte","threshold":2.5,"notify":"ops@example.com"}`, 202, reply},
		serverAPIStep{"GET " + path + "/16", "", 200, `{"data":{"id":"16","attributes":{"status":"installing"}}}`},
		read, read, read,
		serverAPIStep{"DELETE " + path + "/16", "", 404, ""},
	)
	r := &monitorResource{client: c}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"type":"cpu_load","operator":"gte","threshold":2.5,"notify":"ops@example.com"}`)
	checkServerDiags(t, created.Diagnostics)
	var m monitorResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.Threshold.ValueFloat64() != 2.5 || !m.Minutes.IsNull() || !m.StateChangedAt.IsNull() || m.Status.ValueString() != "installed" {
		t.Fatal("incorrect monitor values")
	}
	imported := serverImport(t, r, "test/3/16")
	data := serverDataRead(t, &monitorDataSource{client: c}, `{"organization":"test","server_id":3,"id":16}`)
	if !data.Raw.Equal(imported.Raw) || !data.Raw.Equal(created.State.Raw) {
		t.Fatal("monitor import and reads disagree")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: created.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestMonitorValidation(t *testing.T) {
	r := &monitorResource{}
	var resp resource.ValidateConfigResponse
	r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, `{"organization":"test","server_id":3,"type":"unknown","operator":"=","threshold":5,"minutes":61,"notify":"invalid"}`)}, &resp)
	if len(resp.Diagnostics.Errors()) != 4 {
		t.Fatalf("expected four validation errors, got %v", resp.Diagnostics.Errors())
	}
}
