package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestServerNetworkMembership(t *testing.T) {
	const path = "/api/orgs/test/servers/3/network"
	const config = `{"organization":"test","server_id":3}`
	first := serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"7","attributes":{"id":7}}],"meta":{"next_cursor":"more"}}`}
	last := serverAPIStep{"GET " + path + "?page%5Bcursor%5D=more", "", 200, `{"data":[{"id":"4"},{"attributes":{"id":7}}]}`}
	empty := serverAPIStep{"GET " + path, "", 200, `{"data":[]}`}
	c := serverMockClient(t,
		serverAPIStep{"PUT " + path, `{"servers":[4,7]}`, 202, ""}, empty, first, last,
		first, last, first, last, first, last,
		serverAPIStep{"PUT " + path, `{"servers":[7]}`, 202, ""},
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"attributes":{"id":7}}]}`},
		serverAPIStep{"PUT " + path, `{"servers":[]}`, 202, ""}, empty,
	)
	r := &serverNetworkResource{client: c}
	created := serverCreate(t, r, `{"organization":"test","server_id":3,"servers":[4,7]}`)
	checkServerDiags(t, created.Diagnostics)
	imported := serverImport(t, r, "test/3")
	if !created.State.Raw.Equal(imported.Raw) {
		t.Error("membership changed on import")
	}
	data := serverDataRead(t, &serverNetworkDataSource{client: c}, config)
	if !data.Raw.Equal(imported.Raw) {
		t.Error("resource and data source disagree")
	}
	info := serverDataRead(t, &serverNetworkInfoDataSource{client: c}, config)
	var m serverNetworkInfoDataSourceModel
	checkServerDiags(t, info.Get(t.Context(), &m))
	if m.ServerCount.ValueInt64() != 2 || len(m.Servers.Elements()) != 2 {
		t.Fatal("server count must include distinct members across all pages")
	}
	updated := serverUpdate(t, r, created.State, `{"organization":"test","server_id":3,"servers":[7]}`)
	checkServerDiags(t, updated.Diagnostics)
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: updated.State}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestServerNetworkInvalidIDs(t *testing.T) {
	for _, set := range []types.Set{types.SetNull(types.Int64Type), types.SetUnknown(types.Int64Type)} {
		if _, diags := serverNetworkSetToIDs(t.Context(), set); !diags.HasError() {
			t.Fatal("missing membership must not clear a server network")
		}
	}
	for _, reply := range []string{`{"data":[{}]}`, `{"data":[{"id":"-1"}]}`, `{"data":[{"id":"1","attributes":{"id":2}}]}`} {
		c := serverMockClient(t, serverAPIStep{"GET /network", "", 200, reply})
		if _, err := readServerNetworkMembers(t.Context(), c, "/network"); err == nil {
			t.Errorf("accepted invalid membership %s", reply)
		}
	}
}
