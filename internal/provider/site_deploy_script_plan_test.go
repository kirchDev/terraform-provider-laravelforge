package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteDeployScriptPlan(t *testing.T) {
	const endpoint = singletonPath + "/deployments/script"
	const before = `{` + singletonID + `,"content":"# B","auto_source":false}`
	const planned = `{` + singletonID + `,"content":"# B","auto_source":true}`
	const raw = `{"organization":"other","server_id":8,"site_id":2,"content":"# A","auto_source":true}`
	const current = `{"data":{"attributes":{"content":"# B","auto_source":false}}}`
	t.Run("replacement is not an update", func(t *testing.T) {
		r := &siteDeployScriptResource{client: serverMockClient(t)}
		prior := tfsdk.State(serverPlan(t, r, before))
		result := serverUpdate(t, r, prior, strings.Replace(planned, `"site_id":9`, `"site_id":10`, 1), raw)
		if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) {
			t.Fatal("unexpected deployment script rebind during update")
		}
	})
	t.Run("ignored script and parent", func(t *testing.T) {
		r := &siteDeployScriptResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, current},
			serverAPIStep{"PUT " + endpoint, `{"content":"# B","auto_source":true}`, 200, `{"data":{"attributes":{"content":"# B","auto_source":true}}}`},
		)}
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, before)), planned, raw)
		checkServerDiags(t, result.Diagnostics)
		if !result.State.Raw.Equal(serverPlan(t, r, planned).Raw) {
			t.Fatal("the script or parent was taken from raw configuration")
		}
	})
	for _, latest := range []string{
		`{"data":{"attributes":{"content":"# C","auto_source":false}}}`,
		`{"data":{"attributes":{"content":null,"auto_source":false}}}`,
		`{"data":{"attributes":{"auto_source":false}}}`,
		`{"data":{"attributes":{"content":"# B"}}}`,
	} {
		t.Run("changed or unavailable file", func(t *testing.T) {
			r := &siteDeployScriptResource{client: serverMockClient(t, serverAPIStep{"GET " + endpoint, "", 200, latest})}
			prior := tfsdk.State(serverPlan(t, r, before))
			result := serverUpdate(t, r, prior, planned, raw)
			if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) || strings.Contains(fmt.Sprint(result.Diagnostics), "# ") {
				t.Fatal("expected a safe conflict without changing state")
			}
		})
	}
	t.Run("ignored flag on explicit content change", func(t *testing.T) {
		r := &siteDeployScriptResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, current},
			serverAPIStep{"PUT " + endpoint, `{"content":"# D"}`, 200, `{"data":{"attributes":{"content":"# D","auto_source":false}}}`},
		)}
		plan := strings.Replace(before, "# B", "# D", 1)
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, before)), plan, strings.Replace(plan, "false", "true", 1))
		checkServerDiags(t, result.Diagnostics)
		if !result.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
			t.Fatal("explicit script change failed to preserve the planned flag")
		}
	})
	t.Run("omitted computed flag follows Forge", func(t *testing.T) {
		const changed = `{"data":{"attributes":{"content":"# B","auto_source":true}}}`
		r := &siteDeployScriptResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, changed},
			serverAPIStep{"PUT " + endpoint, `{"content":"# D"}`, 200, strings.Replace(changed, "# B", "# D", 1)},
		)}
		const cfg = `{` + singletonID + `,"content":"# D"}`
		p := serverPlan(t, r, cfg)
		checkServerDiags(t, p.SetAttribute(t.Context(), path.Root("auto_source"), types.BoolUnknown()))
		prior := tfsdk.State(serverPlan(t, r, before))
		resp := resource.UpdateResponse{State: prior}
		r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: serverConfig(t, r, cfg), State: prior}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		if !resp.State.Raw.Equal(serverPlan(t, r, strings.Replace(planned, "# B", "# D", 1)).Raw) {
			t.Fatal("omitted auto_source was overwritten")
		}
	})
	t.Run("known flag changed after plan", func(t *testing.T) {
		r := &siteDeployScriptResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, strings.Replace(current, "false", "true", 1)},
		)}
		prior := tfsdk.State(serverPlan(t, r, before))
		result := serverUpdate(t, r, prior, strings.Replace(before, "# B", "# D", 1), `{`+singletonID+`,"content":"# D"}`)
		if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) {
			t.Fatal("a known plan value was treated as omitted")
		}
	})
	for _, field := range []string{"content", "auto_source"} {
		t.Run("unknown "+field, func(t *testing.T) {
			r := &siteDeployScriptResource{client: serverMockClient(t)}
			p := serverPlan(t, r, planned)
			if field == "content" {
				checkServerDiags(t, p.SetAttribute(t.Context(), path.Root(field), types.StringUnknown()))
			} else {
				checkServerDiags(t, p.SetAttribute(t.Context(), path.Root(field), types.BoolUnknown()))
			}
			prior := tfsdk.State(serverPlan(t, r, before))
			resp := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: serverConfig(t, r, raw), State: prior}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) || strings.Contains(fmt.Sprint(resp.Diagnostics), "# ") {
				t.Fatal("unresolved input did not stop the update safely")
			}
		})
	}
}
