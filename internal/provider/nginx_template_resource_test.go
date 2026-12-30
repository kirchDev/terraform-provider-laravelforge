package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccNginxTemplate(t *testing.T) {
	mock := newMockForge(t, mockOpts{
		typeName: "nginxTemplates",
		onRead: func(attributes map[string]any) {
			// A final newline from the server must not cause another PUT.
			if content, ok := attributes["content"].(string); ok && !strings.HasSuffix(content, "\n") {
				attributes["content"] = content + "\n"
			}
		},
	})
	config := func(content string) string {
		return fmt.Sprintf(`
resource "laravelforge_nginx_template" "test" {
 organization = "test"
 server_id = 7
 name = "App"
 content = %q
}
`, content)
	}
	const address = "laravelforge_nginx_template.test"
	const original = "server {\r\n  listen 80;\r\n}"
	const changed = "server {\n  listen 8080;\n}\n"
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: config(original), Check: acctest.TestCheckResourceAttr(address, "content", original)},
			{Config: config(original), PlanOnly: true},
			{Config: config(changed), Check: acctest.TestCheckResourceAttr(address, "content", changed)},
			{ResourceName: address, ImportState: true, ImportStateVerify: true, ImportStateIdFunc: importIDFunc(address, "organization", "server_id", "id")},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	var writes []string
	for _, req := range mock.requests {
		if !strings.HasPrefix(req, "GET ") {
			writes = append(writes, req)
		}
	}
	const root = "/api/orgs/test/servers/7/nginx/templates"
	if strings.Join(writes, ",") != "POST "+root+",PUT "+root+"/1,DELETE "+root+"/1" {
		t.Errorf("unexpected template mutations: %v", writes)
	}
}

func TestNginxTemplateDriftAndRemoval(t *testing.T) {
	const read = "GET /api/orgs/test/servers/7/nginx/templates/5"
	r := &nginxTemplateResource{client: serverMockClient(t,
		serverAPIStep{read, "", 200, `{"data":{"id":"5","attributes":{"name":"App","content":"original\n","created_at":null,"updated_at":null}}}`},
		serverAPIStep{read, "", 200, `{"data":{"id":"5","attributes":{"name":"App","content":"changed\n"}}}`},
		serverAPIStep{read, "", 404, ""},
	)}
	state := serverImport(t, r, "test/7/5")
	var createdAt types.String
	checkServerDiags(t, state.GetAttribute(t.Context(), path.Root("created_at"), &createdAt))
	if !createdAt.IsNull() {
		t.Fatal("nullable template timestamp lost on import")
	}
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	stateString(t, resp.State, path.Root("content"), "changed\n")
	r.Read(t.Context(), resource.ReadRequest{State: resp.State}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	if !resp.State.Raw.IsNull() {
		t.Fatal("missing template retained in state")
	}
}
