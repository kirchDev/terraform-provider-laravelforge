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

func TestSiteUpdatePlan(t *testing.T) {
	const read = "GET /api/orgs/test/sites/9"
	const tagged = read + "?include=tags"
	const put = "PUT " + singletonPath
	const scope = `{"organization":"test","server_id":7`
	const settings = `,"name":"app.test","type":"php","root_directory":"/B","web_directory":"/web","php_version":"php83","push_to_deploy":false`
	const git = `,"source_control_provider":"github","source_control_provider_id":3,"repository":"org/app","branch":"main"`
	const versions = `,"generate_deploy_key":true,"public_deploy_key":"public","private_deploy_key_wo_version":1,"statamic_super_user_password_wo_version":1`
	const priorJSON = scope + `,"id":9` + settings + git + versions + `,"deployment_retention":4}`
	const config = scope + settings + git + versions + `,"private_deploy_key_wo":"private-marker","statamic_super_user_password_wo":"password-marker","deployment_retention":7}`
	const current = `{"data":{"type":"sites","id":"9","relationships":{"server":{"data":{"type":"servers","id":"7"}}},"attributes":{"name":"app.test","type":"php","status":"installed","root_directory":"/B","web_directory":"/web","php_version":"php83","quick_deploy":false,"repository":{"provider":"github","url":"https://scm.test/org/app.git","branch":"main","status":"installed"},"deployment_retention":4}}}`
	updated := strings.Replace(current, `"deployment_retention":4`, `"deployment_retention":7`, 1)
	planned := strings.Replace(priorJSON, `"deployment_retention":4`, `"deployment_retention":7`, 1)
	reconnect := strings.Replace(planned, "org/app", "org/next", 1)
	t.Run("validate supplied pairs without quoting sensitive lines", func(t *testing.T) {
		r := &siteResource{}
		validator, ok := any(r).(resource.ResourceWithValidateConfig)
		if !ok {
			t.Fatal("validate the original pairs before lifecycle processing")
		}
		for _, k := range []string{"private_deploy_key_wo", "statamic_super_user_password_wo"} {
			raw := strings.Replace(config, `,"`+k+`_version":1`, "", 1)
			var resp resource.ValidateConfigResponse
			validator.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, raw)}, &resp)
			if !resp.Diagnostics.HasError() || strings.Contains(fmt.Sprint(resp.Diagnostics), "-marker") {
				t.Fatal("missing or unsafe pair validation")
			}
			for _, issue := range resp.Diagnostics.Errors() {
				if _, ok := issue.(diag.DiagnosticWithPath); ok {
					t.Fatal("an attribute diagnostic can expose the private line in CLI output")
				}
			}
		}
	})
	t.Run("retained revisions do not need creation secrets during planning", func(t *testing.T) {
		r := &siteResource{}
		p := serverPlan(t, r, planned)
		resp := resource.ModifyPlanResponse{Plan: p}
		r.ModifyPlan(t.Context(), resource.ModifyPlanRequest{
			Plan: p, Config: serverConfig(t, r, planned), State: tfsdk.State(serverPlan(t, r, priorJSON)),
		}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		if len(resp.RequiresReplace) != 0 {
			t.Fatal("unchanged creation revisions requested replacement")
		}
	})
	for name, raw := range map[string]string{
		"site settings":      strings.NewReplacer("php83", "php85", `"php"`, `"laravel"`, "/B", "/A", "/web", "/other", "false", "true", "main", "release").Replace(config),
		"Git connection":     strings.NewReplacer("github", "gitlab", "org/app", "org/other", `"source_control_provider_id":3`, `"source_control_provider_id":8`).Replace(config),
		"creation revisions": strings.ReplaceAll(config, `_wo_version":1`, `_wo_version":2`),
	} {
		t.Run("ignore "+name, func(t *testing.T) {
			r := &siteResource{client: serverMockClient(t,
				serverAPIStep{tagged, "", 200, current},
				serverAPIStep{put, `{"deployment_retention":7}`, 202, ""},
				serverAPIStep{tagged, "", 200, updated},
			)}
			result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, priorJSON)), planned, raw)
			checkServerDiags(t, result.Diagnostics)
			var state siteResourceModel
			checkServerDiags(t, result.State.Get(t.Context(), &state))
			if state.DeploymentRetention.ValueInt64() != 7 || state.PrivateDeployKeyWOVersion.ValueInt64() != 1 || state.StatamicSuperUserPasswordWOVersion.ValueInt64() != 1 || !state.PrivateDeployKeyWO.IsNull() || !state.StatamicSuperUserPasswordWO.IsNull() {
				t.Fatal("wrong retention, revision or write-only material in state")
			}
		})
	}
	t.Run("planned Git update before site update", func(t *testing.T) {
		changed := strings.Replace(current, "org/app", "org/next", 1)
		r := &siteResource{client: serverMockClient(t,
			serverAPIStep{tagged, "", 200, current},
			serverAPIStep{put + "/git", `{"source_control_provider":"github","source_control_provider_id":3,"repository":"org/next","branch":"main"}`, 202, ""},
			serverAPIStep{read, "", 200, changed},
			serverAPIStep{tagged, "", 200, changed},
			serverAPIStep{put, `{"deployment_retention":7}`, 202, ""},
			serverAPIStep{tagged, "", 200, strings.Replace(updated, "org/app", "org/next", 1)},
		)}
		raw := strings.NewReplacer("org/app", "org/next", "main", "other", "github", "gitlab", `"organization":"test"`, `"organization":"other"`, `"server_id":7`, `"server_id":8`).Replace(config)
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, priorJSON)), reconnect, raw)
		checkServerDiags(t, result.Diagnostics)
		stateString(t, result.State, path.Root("organization"), "test")
		var server types.Int64
		checkServerDiags(t, result.State.GetAttribute(t.Context(), path.Root("server_id"), &server))
		if server.ValueInt64() != 7 {
			t.Fatal("Git change rebound the site to a different server")
		}
		stateString(t, result.State, path.Root("repository"), "org/next")
		stateString(t, result.State, path.Root("branch"), "main")
	})
	t.Run("replacement is not an update", func(t *testing.T) {
		r := &siteResource{client: serverMockClient(t)}
		prior := tfsdk.State(serverPlan(t, r, priorJSON))
		result := serverUpdate(t, r, prior, strings.Replace(reconnect, `"server_id":7`, `"server_id":8`, 1), config)
		if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) {
			t.Fatal("unexpected site rebind during update")
		}
	})
	t.Run("planned baseline only", func(t *testing.T) {
		r := &siteResource{client: serverMockClient(t)}
		plan := strings.Replace(priorJSON, "}", `,"database_id":17}`, 1)
		raw := strings.ReplaceAll(strings.Replace(config, `"deployment_retention":7`, `"deployment_retention":4,"database_id":17`, 1), `_wo_version":1`, `_wo_version":2`)
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, priorJSON)), plan, raw)
		checkServerDiags(t, result.Diagnostics)
		if !result.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
			t.Fatal("an ignored revision changed the baseline")
		}
	})
	t.Run("null PHP version preserves prior input", func(t *testing.T) {
		r := &siteResource{client: serverMockClient(t,
			serverAPIStep{tagged, "", 200, strings.Replace(current, `"php83"`, "null", 1)},
			serverAPIStep{put, `{"deployment_retention":7}`, 202, ""},
			serverAPIStep{tagged, "", 200, strings.Replace(updated, `"php83"`, "null", 1)},
		)}
		result := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, priorJSON)), planned, strings.Replace(config, "php83", "php85", 1))
		checkServerDiags(t, result.Diagnostics)
		stateString(t, result.State, path.Root("php_version"), "php83")
	})
	t.Run("omitted computed fields follow Forge", func(t *testing.T) {
		fresh := strings.NewReplacer("/B", "/C", "org/app", "org/latest")
		r := &siteResource{client: serverMockClient(t,
			serverAPIStep{tagged, "", 200, fresh.Replace(current)},
			serverAPIStep{put, `{"deployment_retention":7}`, 202, ""},
			serverAPIStep{tagged, "", 200, fresh.Replace(updated)},
		)}
		p := serverPlan(t, r, planned)
		for _, k := range []string{"root_directory", "repository"} {
			checkServerDiags(t, p.SetAttribute(t.Context(), path.Root(k), types.StringUnknown()))
		}
		prior := tfsdk.State(serverPlan(t, r, priorJSON))
		cfg := serverConfig(t, r, scope+`,"type":"php","deployment_retention":7}`)
		resp := resource.UpdateResponse{State: prior}
		r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: cfg, State: prior}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		stateString(t, resp.State, path.Root("root_directory"), "/C")
		stateString(t, resp.State, path.Root("repository"), "org/latest")
	})
	t.Run("ignored PHP version on an import without a version", func(t *testing.T) {
		noVersion := func(raw string) string { return strings.Replace(raw, `"php83"`, "null", 1) }
		r := &siteResource{client: serverMockClient(t,
			serverAPIStep{tagged, "", 200, noVersion(current)},
			serverAPIStep{put, `{"deployment_retention":7}`, 202, ""},
			serverAPIStep{tagged, "", 200, noVersion(updated)},
		)}
		p := serverPlan(t, r, planned)
		checkServerDiags(t, p.SetAttribute(t.Context(), path.Root("php_version"), types.StringUnknown()))
		prior := tfsdk.State(serverPlan(t, r, noVersion(priorJSON)))
		cfg := serverConfig(t, r, strings.Replace(config, "php83", "php85", 1))
		resp := resource.UpdateResponse{State: prior}
		r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: cfg, State: prior}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		var version types.String
		checkServerDiags(t, resp.State.GetAttribute(t.Context(), path.Root("php_version"), &version))
		if !version.IsNull() {
			t.Fatal("imported PHP version was taken from raw configuration")
		}
	})
	for name, latest := range map[string]string{
		"repository reverted": current,
		"new directory":       strings.NewReplacer("/B", "/C", "org/app", "org/next").Replace(current),
	} {
		t.Run("conflict after Git "+name, func(t *testing.T) {
			r := &siteResource{client: serverMockClient(t,
				serverAPIStep{tagged, "", 200, current},
				serverAPIStep{put + "/git", `{"source_control_provider":"github","source_control_provider_id":3,"repository":"org/next","branch":"main"}`, 202, ""},
				serverAPIStep{read, "", 200, strings.Replace(current, "org/app", "org/next", 1)},
				serverAPIStep{tagged, "", 200, latest},
			)}
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			result := serverUpdate(t, r, prior, reconnect, strings.Replace(config, "org/app", "org/next", 1))
			if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) {
				t.Fatal("an intervening change must stop the second PUT")
			}
		})
	}
	for name, latest := range map[string]string{
		"directory":  strings.Replace(current, "/B", "/C", 1),
		"repository": strings.Replace(current, "org/app", "org/late", 1),
		"branch":     strings.Replace(current, "main", "late", 1),
		"provider":   strings.Replace(current, "github", "gitlab", 1),
		"pending":    strings.Replace(current, "installed", "installing", 1),
		"incomplete": strings.Replace(current, `"status":"installed",`, "", 1),
	} {
		t.Run("conflict before Git "+name, func(t *testing.T) {
			r := &siteResource{client: serverMockClient(t, serverAPIStep{tagged, "", 200, latest})}
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			result := serverUpdate(t, r, prior, reconnect, strings.Replace(config, "org/app", "org/next", 1))
			if !result.Diagnostics.HasError() || !result.State.Raw.Equal(prior.Raw) || strings.Contains(fmt.Sprint(result.Diagnostics), "-marker") {
				t.Fatal("expected a safe conflict before changing Git or site settings")
			}
		})
	}
	for field, unknown := range map[string]any{
		"type": types.StringUnknown(), "root_directory": types.StringUnknown(), "php_version": types.StringUnknown(),
		"web_directory": types.StringUnknown(), "push_to_deploy": types.BoolUnknown(), "deployment_retention": types.Int64Unknown(),
		"repository": types.StringUnknown(), "source_control_provider": types.StringUnknown(), "source_control_provider_id": types.Int64Unknown(),
		"branch": types.StringUnknown(), "private_deploy_key_wo_version": types.Int64Unknown(),
	} {
		t.Run("unresolved "+field, func(t *testing.T) {
			r := &siteResource{client: serverMockClient(t)}
			p := serverPlan(t, r, reconnect)
			checkServerDiags(t, p.SetAttribute(t.Context(), path.Root(field), unknown))
			prior := tfsdk.State(serverPlan(t, r, priorJSON))
			resp := resource.UpdateResponse{State: prior}
			r.Update(t.Context(), resource.UpdateRequest{Plan: p, Config: serverConfig(t, r, config), State: prior}, &resp)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(prior.Raw) {
				t.Fatal("unresolved input did not stop the update safely")
			}
		})
	}
}
