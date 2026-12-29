package provider

import (
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOperationOutputs(t *testing.T) {
	for _, tc := range []struct {
		source                                  datasource.DataSource
		input, endpoint, field, response, value string
	}{
		{NewServerEventOutputDataSource(), `{"organization":"test","server_id":7,"event_id":34}`, "/api/orgs/test/servers/7/events/34/output", "output", `{"data":{"attributes":{"output":"event\noutput"}}}`, "event\noutput"},
		{NewSiteDeploymentLogDataSource(), `{` + singletonID + `,"deployment_id":45}`, singletonPath + "/deployments/45/log", "output", `{"data":{"attributes":{"output":"deployed"}}}`, "deployed"},
		{NewSiteCommandOutputDataSource(), `{` + singletonID + `,"command_id":56}`, singletonPath + "/commands/56/output", "output", `{"data":{"attributes":{"output":""}}}`, ""},
		{NewRedirectRulesExportDataSource(), `{` + singletonID + `}`, singletonPath + "/redirect-rules/export", "csv", "\uFEFFfrom,to,type\r\n\"/a,b\",/b,301\r\n", "\uFEFFfrom,to,type\r\n\"/a,b\",/b,301\r\n"},
	} {
		d := tc.source.(*operationOutputDataSource)
		t.Run(d.suffix, func(t *testing.T) {
			d.client = serverMockClient(t, serverAPIStep{"GET " + tc.endpoint, "", 200, tc.response})
			var schema datasource.SchemaResponse
			d.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
			if !schema.Schema.Attributes[tc.field].IsSensitive() {
				t.Error("operation output must be sensitive")
			}
			state := serverDataRead(t, d, tc.input)
			stateString(t, state, path.Root(tc.field), tc.value)
			stateString(t, state, path.Root("organization"), "test")
		})
	}
}

func TestOperationMetadata(t *testing.T) {
	const command = `{"data":{"id":"3","attributes":{"command":"echo hello","status":"failed","exit_code":1,"error_output":"private error","user_id":9,"duration":"30s"}}}`
	const deployment = `{"data":{"id":"3","attributes":{"type":"manual","status":"finished","commit":{"hash":"abc","author":"Test","message":"Update","branch":"dev"}},"relationships":{"initiator":{"data":{"type":"users","id":"23"}}}}}`
	const event = `{"data":{"id":"22","attributes":{"description":"deployed","ran_as":"forge"},"relationships":{"initiator":{"data":{"type":"users","id":"23"}},"site":{"data":{"type":"sites","id":"9"}}}}}`
	c := serverMockClient(t,
		serverAPIStep{"GET " + singletonPath + "/commands/3", "", 200, command},
		serverAPIStep{"GET " + singletonPath + "/commands/3", "", 200, command},
		serverAPIStep{"GET " + singletonPath + "/deployments/3", "", 200, deployment},
		serverAPIStep{"GET /api/orgs/test/servers/7/events/22", "", 200, event},
	)
	const query = `{` + singletonID + `,"id":3}`
	first := serverDataRead(t, &siteCommandDataSource{client: c}, query)
	if strings.Contains(first.Raw.String(), "private error") {
		t.Error("stored error output without opt-in")
	}
	var code types.Int64
	checkServerDiags(t, first.GetAttribute(t.Context(), path.Root("exit_code"), &code))
	if code.ValueInt64() != 1 {
		t.Error("command exit code unavailable")
	}
	detailed := serverDataRead(t, &siteCommandDataSource{client: c}, `{`+singletonID+`,"id":3,"include_sensitive":true}`)
	stateString(t, detailed, path.Root("error_output"), "private error")
	release := serverDataRead(t, &siteDeploymentDataSource{client: c}, query)
	stateString(t, release, path.Root("commit").AtName("hash"), "abc")
	stateString(t, release, path.Root("commit").AtName("branch"), "dev")
	stateString(t, release, path.Root("initiator_id"), "23")
	activity := serverDataRead(t, &serverEventDataSource{client: c}, `{"organization":"test","server_id":7,"id":"22"}`)
	stateString(t, activity, path.Root("initiator_id"), "23")
	stateString(t, activity, path.Root("site_id"), "9")
}

func TestWebhookAcceptedAndPaginated(t *testing.T) {
	const hooks = singletonPath + "/webhooks"
	const item = hooks + "/6"
	const same = `{"id":"5","attributes":{"url":"https://example.test/notify"}}`
	const created = `{"id":"6","attributes":{"url":"https://example.test/notify","created_at":"now","updated_at":"later"}}`
	const single = `{"data":` + created + `}`
	c := serverMockClient(t,
		serverAPIStep{"GET " + hooks, "", 200, `{"data":[` + same + `]}`},
		serverAPIStep{"POST " + hooks, `{"url":"https://example.test/notify"}`, 202, ""},
		serverAPIStep{"GET " + hooks, "", 200, `{"data":[` + same + `],"meta":{"next_cursor":"more"}}`},
		serverAPIStep{"GET " + hooks + "?page%5Bcursor%5D=more", "", 200, `{"data":[` + created + `]}`},
		serverAPIStep{"GET " + item, "", 200, single},
		serverAPIStep{"GET " + item, "", 200, single},
		serverAPIStep{"GET " + item, "", 200, single},
		serverAPIStep{"DELETE " + item, "", 202, ""},
		serverAPIStep{"GET " + item, "", 404, ""},
	)
	r := &webhookResource{client: c}
	resp := serverCreate(t, r, `{`+singletonID+`,"url":"https://example.test/notify"}`)
	checkServerDiags(t, resp.Diagnostics)
	stateString(t, resp.State, path.Root("updated_at"), "later")
	imported := serverImport(t, r, "test/7/9/6")
	if !resp.State.Raw.Equal(imported.Raw) {
		t.Error("webhook import changed the state")
	}
	data := serverDataRead(t, &webhookDataSource{client: c}, `{`+singletonID+`,"id":6}`)
	stateString(t, data, path.Root("created_at"), "now")
	orgDelete(t, r, resp.State)
}
