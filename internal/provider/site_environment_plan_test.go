package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestSiteEnvironmentPlan(t *testing.T) {
	const endpoint = singletonPath + "/environment"
	const base = `{` + singletonID + `,"environment":"# B","encryption_key":"key-B","cache":false`
	const before = base + `,"content":"# B","queues":false}`
	const planned = base + `,"queues":true}`
	const raw = `{"organization":"other","server_id":8,"site_id":2,"environment":"# A","encryption_key":"key-A","cache":true,"queues":true}`
	const current = `{"data":{"attributes":{"content":"# B\r\n"}}}`
	const versioned = `{` + singletonID + `,"environment_wo_version":1,"encryption_key_wo_version":1`
	t.Run("validation does not point the CLI at a secret", func(t *testing.T) {
		r := &siteEnvironmentResource{}
		for _, invalid := range []string{
			`{"environment_wo":"# B"}`, `{"environment":"# B","encryption_key_wo":"key-B"}`,
			`{"environment":"# B","environment_wo":"# D","environment_wo_version":2}`,
			`{"environment":"# B","encryption_key":"key-B","encryption_key_wo":"key-D","encryption_key_wo_version":2}`,
		} {
			var resp resource.ValidateConfigResponse
			r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, invalid)}, &resp)
			if !resp.Diagnostics.HasError() {
				t.Fatal("invalid environment was accepted")
			}
			for _, issue := range resp.Diagnostics.Errors() {
				if _, ok := issue.(diag.DiagnosticWithPath); ok {
					t.Fatal("the CLI might quote an assignment containing the file or key")
				}
			}
		}
	})
	t.Run("replacement is not an update", func(t *testing.T) {
		r := &siteEnvironmentResource{client: serverMockClient(t)}
		prior := tfsdk.State(serverPlan(t, r, before))
		result := serverUpdate(t, r, prior, strings.Replace(planned, `"site_id":9`, `"site_id":10`, 1), raw)
		if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) {
			t.Fatal("unexpected environment rebind during update")
		}
	})
	t.Run("ignored file, key, cache and parent", func(t *testing.T) {
		r := &siteEnvironmentResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, current},
			serverAPIStep{"PUT " + endpoint, `{"environment":"# B\r\n","cache":false,"queues":true}`, 202, ""},
			serverAPIStep{"GET " + endpoint, "", 200, current},
		)}
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, before)), planned, raw)
		checkServerDiags(t, result.Diagnostics)
		want := base + `,"queues":true,"content":"# B\r\n"}`
		if !result.State.Raw.Equal(serverPlan(t, r, want).Raw) {
			t.Fatal("file, option, parent or key was taken from raw configuration")
		}
	})
	t.Run("ignored queue and explicit key removal", func(t *testing.T) {
		r := &siteEnvironmentResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, current},
			serverAPIStep{"PUT " + endpoint, `{"environment":"# B\r\n","cache":false,"queues":false,"encryption_key":null}`, 202, ""},
			serverAPIStep{"GET " + endpoint, "", 200, current},
		)}
		p := strings.Replace(before, `,"encryption_key":"key-B"`, "", 1)
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, before)), p, strings.Replace(p, `"queues":false`, `"queues":true`, 1))
		checkServerDiags(t, result.Diagnostics)
	})
	for _, tc := range []struct{ name, prior, plan, config, latest string }{
		{"late file", before, planned, raw, `{"content":"# C"}`},
		{"late explicit edit", before, strings.Replace(planned, "# B", "# A", 1), raw, `{"content":"# C"}`},
		{"missing file", before, planned, raw, `{}`},
		{"null file", before, planned, raw, `{"content":null}`},
		{"ignored file revision", versioned + `}`, versioned + `,"cache":true}`, `{` + singletonID + `,"environment_wo_version":2,"environment_wo":"# A","encryption_key_wo_version":1,"encryption_key_wo":"key-B","cache":true}`, `{"content":"# B"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &siteEnvironmentResource{client: serverMockClient(t,
				serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":` + tc.latest + `}}`},
			)}
			prior := tfsdk.State(serverPlan(t, r, tc.prior))
			result := serverUpdate(t, r, prior, tc.plan, tc.config)
			diagnostic := fmt.Sprint(result.Diagnostics)
			if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) || strings.Contains(diagnostic, "# ") || strings.Contains(diagnostic, "key-") {
				t.Fatal("expected a safe conflict without changing state")
			}
		})
	}
	t.Run("ignored key revision", func(t *testing.T) {
		r := &siteEnvironmentResource{client: serverMockClient(t,
			serverAPIStep{"GET " + endpoint, "", 200, current},
			serverAPIStep{"PUT " + endpoint, `{"environment":"# B\r\n","cache":true}`, 202, ""},
			serverAPIStep{"GET " + endpoint, "", 200, current},
		)}
		prior := tfsdk.State(serverPlan(t, r, versioned+`}`))
		plan := versioned + `,"cache":true}`
		cfg := `{"organization":"test","server_id":7,"site_id":10,"environment_wo_version":1,"environment_wo":"# B","encryption_key_wo_version":2,"encryption_key_wo":"key-A","cache":true}`
		result := serverUpdate(t, r, prior, plan, cfg)
		checkServerDiags(t, result.Diagnostics)
		if !result.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
			t.Fatal("unexpected revision or write-only material in state")
		}
	})
	t.Run("explicit rotation", func(t *testing.T) {
		r := &siteEnvironmentResource{client: serverMockClient(t,
			serverAPIStep{"PUT " + endpoint, `{"environment":"# D","encryption_key":"key-D"}`, 202, ""},
			serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"content":"# D"}}}`},
		)}
		prior := tfsdk.State(serverPlan(t, r, versioned+`}`))
		plan := `{` + singletonID + `,"environment_wo_version":2,"encryption_key_wo_version":2}`
		cfg := strings.TrimSuffix(plan, "}") + `,"environment_wo":"# D","encryption_key_wo":"key-D"}`
		result := serverUpdate(t, r, prior, plan, cfg)
		checkServerDiags(t, result.Diagnostics)
		if !result.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
			t.Fatal("rotation did not persist just the revisions and scope")
		}
	})
	for _, field := range []string{"environment_wo", "encryption_key_wo"} {
		t.Run("mismatched revision for "+field, func(t *testing.T) {
			r := &siteEnvironmentResource{client: serverMockClient(t)}
			prior := tfsdk.State(serverPlan(t, r, versioned+`}`))
			p := strings.ReplaceAll(versioned+`}`, `_version":1`, `_version":2`)
			cfg := strings.Replace(p, field+`_version":2`, field+`_version":3`, 1)
			cfg = strings.TrimSuffix(cfg, "}") + `,"environment_wo":"# D","encryption_key_wo":"key-D"}`
			result := serverUpdate(t, r, prior, p, cfg)
			if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) || strings.Contains(fmt.Sprint(result.Diagnostics), "-D") {
				t.Fatal("an unconfirmed revision must not authorize the write")
			}
		})
	}
	for field, unknown := range map[string]any{
		"environment": types.StringUnknown(), "cache": types.BoolUnknown(), "queues": types.BoolUnknown(),
		"encryption_key": types.StringUnknown(), "environment_wo_version": types.Int64Unknown(), "encryption_key_wo_version": types.Int64Unknown(),
	} {
		t.Run("unknown "+field, func(t *testing.T) {
			r := &siteEnvironmentResource{client: serverMockClient(t)}
			p := serverPlan(t, r, planned)
			checkServerDiags(t, p.SetAttribute(t.Context(), path.Root(field), unknown))
			prior := tfsdk.State(serverPlan(t, r, before))
			resp := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: serverConfig(t, r, raw), State: prior}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatal("unresolved input did not stop the update safely")
			}
		})
	}
}
