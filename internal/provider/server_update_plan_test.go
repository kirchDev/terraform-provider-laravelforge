package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestServerUpdateUsesPlannedSettings(t *testing.T) {
	const get = "GET /api/orgs/test/servers/9?include=tags"
	const put = "PUT /api/orgs/test/servers/9"
	const fields = `{"organization":"test","id":9,"type":"web","cloud_provider":"aws",`
	const settings = `"ip_address":"192.0.2.1","private_ip_address":"10.0.0.1","timezone":"UTC",`
	const initial = fields + settings + `"is_ready":true,"name":"old","tags":["prod","edge"],"preserve_at_provider":true}`
	const plan = fields + settings + `"name":"new","tags":["prod","edge"],"preserve_at_provider":true}`
	const config = fields + `"name":"new","tags":["prod"],"ip_address":"192.0.2.2","private_ip_address":"10.0.0.2","timezone":"Europe/Berlin","preserve_at_provider":false}`
	const attrs = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"provider":"aws","type":"web","is_ready":true,` + settings + `"name":"old"}`
	const both = attrs + `,"relationships":{"tags":{"data":[{"id":"2"},{"id":"1"}]}}},"included":[{"type":"tags","id":"1","attributes":{"name":"prod"}},{"type":"tags","id":"2","attributes":{"name":"edge"}}]}`
	const one = attrs + `,"relationships":{"tags":{"data":[{"id":"1"}]}}},"included":[{"type":"tags","id":"1","attributes":{"name":"prod"}}]}`
	const shorter = fields + settings + `"name":"old","tags":["prod"],"preserve_at_provider":true}`
	renamed := strings.Replace(both, `"old"`, `"new"`, 1)
	t.Run("rename only", func(t *testing.T) {
		r := &serverResource{client: serverMockClient(t,
			serverAPIStep{get, "", 200, both},
			serverAPIStep{put, `{"name":"new"}`, 200, ""},
			serverAPIStep{get, "", 200, renamed},
		)}
		prior := tfsdk.State(serverPlan(t, r, initial))
		out := serverUpdate(t, r, prior, plan, config)
		checkServerDiags(t, out.Diagnostics)
		var got, expected serverResourceModel
		checkServerDiags(t, out.State.Get(t.Context(), &got))
		checkServerDiags(t, serverPlan(t, r, plan).Get(t.Context(), &expected))
		if !got.PreserveAtProvider.ValueBool() || !got.Tags.Equal(expected.Tags) || !got.Name.Equal(expected.Name) {
			t.Fatal("ignored settings changed on rename")
		}
	})
	t.Run("approved removal", func(t *testing.T) {
		r := &serverResource{client: serverMockClient(t,
			serverAPIStep{get, "", 200, both},
			serverAPIStep{put, `{"tags":["prod"]}`, 200, ""},
			serverAPIStep{get, "", 200, one},
		)}
		prior := tfsdk.State(serverPlan(t, r, initial))
		out := serverUpdate(t, r, prior, shorter)
		checkServerDiags(t, out.Diagnostics)
	})
	t.Run("target already reached", func(t *testing.T) {
		r := &serverResource{client: serverMockClient(t, serverAPIStep{get, "", 200, one})}
		prior := tfsdk.State(serverPlan(t, r, initial))
		out := serverUpdate(t, r, prior, shorter)
		checkServerDiags(t, out.Diagnostics)
		var got serverResourceModel
		checkServerDiags(t, out.State.Get(t.Context(), &got))
		if len(got.Tags.Elements()) != 1 || !got.Tags.Elements()[0].Equal(types.StringValue("prod")) {
			t.Fatal("did not save the confirmed tags")
		}
	})
	for _, tc := range []struct{ name, reply string }{
		{"other tag", strings.Replace(both, `"edge"`, `"other"`, 1)},
		{"missing tags", attrs + "}}"},
		{"not ready", strings.Replace(both, `"is_ready":true`, `"is_ready":false`, 1)},
		{"other server", strings.Replace(both, `"id":9`, `"id":10`, 1)},
		{"changed timezone", strings.Replace(both, `"UTC"`, `"Europe/Paris"`, 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverResource{client: serverMockClient(t, serverAPIStep{get, "", 200, tc.reply})}
			prior := tfsdk.State(serverPlan(t, r, initial))
			out := serverUpdate(t, r, prior, shorter)
			if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
				t.Fatal("an unsafe update must retain the original server and stop before PUT")
			}
		})
	}
	t.Run("missing tags after PUT", func(t *testing.T) {
		r := &serverResource{client: serverMockClient(t,
			serverAPIStep{get, "", 200, both},
			serverAPIStep{put, `{"tags":["prod"]}`, 200, ""},
			serverAPIStep{get, "", 200, attrs + "}}"},
		)}
		prior := tfsdk.State(serverPlan(t, r, initial))
		out := serverUpdate(t, r, prior, shorter)
		if !out.Diagnostics.HasError() || !out.State.Raw.Equal(prior.Raw) {
			t.Fatal("the requested tags cannot stand in for a missing confirmation")
		}
	})
}
