package provider

import (
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestServerSSHKeyAsync(t *testing.T) {
	const path = "/api/orgs/test/servers/3/ssh-keys"
	const item = `{"id":"30","attributes":{"name":"laptop","user":"app","status":"installed","created_by":7,"updated_at":"now"}}`
	read := serverAPIStep{"GET " + path + "/30", "", 200, `{"data":` + item + `}`}
	c := serverMockClient(t,
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"24"}]}`},
		serverAPIStep{"POST " + path, `{"name":"laptop","user":"app","key":"ssh-ed25519 mock"}`, 202, ""},
		serverAPIStep{"GET " + path, "", 200, `{"data":[{"id":"24"},{"id":"28","attributes":{"name":"laptop","user":"forge"}},` + item + `]}`},
		read, read, read,
		serverAPIStep{"DELETE " + path + "/30", "", 202, ""},
		serverAPIStep{"GET " + path + "/30", "", 404, ""},
	)
	r := &serverSSHKeyResource{client: c}
	resp := serverCreate(t, r, `{"organization":"test","server_id":3,"name":"laptop","username":"app","public_key":"ssh-ed25519 mock"}`)
	checkServerDiags(t, resp.Diagnostics)
	var m serverSSHKeyResourceModel
	checkServerDiags(t, resp.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 30 || !m.Username.Equal(m.User) || m.CreatedBy.ValueInt64() != 7 || m.UpdatedAt.ValueString() != "now" || m.PublicKey.IsNull() {
		t.Fatal("SSH key state is incomplete")
	}
	imported := serverImport(t, r, "test/3/30")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.PublicKey.IsNull() || m.User.ValueString() != "app" {
		t.Fatal("import must not invent a public key")
	}
	data := serverDataRead(t, &serverSSHKeyDataSource{client: c}, `{"organization":"test","server_id":3,"id":30}`)
	var d serverSSHKeyDataSourceModel
	checkServerDiags(t, data.Get(t.Context(), &d))
	if d.User.ValueString() != "app" || !d.User.Equal(d.Username) || !d.CreatedBy.Equal(m.CreatedBy) {
		t.Fatal("incorrect SSH key data source")
	}
	var deleted resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &deleted)
	checkServerDiags(t, deleted.Diagnostics)
}

func TestServerSSHKeyErrorPreservesID(t *testing.T) {
	const path = "/api/orgs/test/servers/3/ssh-keys"
	r := &serverSSHKeyResource{client: serverMockClient(t,
		serverAPIStep{"GET " + path, "", 200, `{"data":[]}`},
		serverAPIStep{"POST " + path, `{"name":"laptop","user":"forge","key":"ssh-ed25519 mock"}`, 202, `{"data":{"id":"91"}}`},
		serverAPIStep{"GET " + path + "/91", "", 403, ""},
	)}
	resp := serverCreate(t, r, `{"organization":"test","server_id":3,"name":"laptop","public_key":"ssh-ed25519 mock"}`)
	if !resp.Diagnostics.HasError() {
		t.Fatal("expected a read error")
	}
	var m serverSSHKeyResourceModel
	checkServerDiags(t, resp.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 91 || m.Organization.ValueString() != "test" || m.ServerID.ValueInt64() != 3 {
		t.Fatal("lost the confirmed SSH key ID")
	}
}

func TestAccServerSSHKeyAlias(t *testing.T) {
	const path = "/api/orgs/test/servers/3/ssh-keys"
	const item = `{"id":"9","attributes":{"name":"laptop","user":"app","status":"installed","created_by":null}}`
	var mu sync.Mutex
	writes := 0
	installed := false
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + path:
			result := ""
			if installed {
				result = item
			}
			_, _ = io.WriteString(w, `{"data":[`+result+`]}`)
		case "POST " + path:
			body := decodeBody(req)
			if body["user"] != "app" || body["username"] != nil || body["key"] != "ssh-ed25519 mock" {
				t.Error("wrong SSH key body")
			}
			writes++
			installed = true
			w.WriteHeader(202)
		case "GET " + path + "/9":
			if !installed {
				w.WriteHeader(404)
				return
			}
			_, _ = io.WriteString(w, `{"data":`+item+`}`)
		case "DELETE " + path + "/9":
			installed = false
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_server_ssh_key.test"
	const legacy = `
resource "laravelforge_server_ssh_key" "test" {
  organization = "test"
  server_id = 3
  name = "laptop"
  username = "app"
  public_key = "ssh-ed25519 mock"
}
`
	modern := strings.Replace(legacy, "username", "user", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: legacy, Check: acctest.TestCheckResourceAttr(rn, "user", "app")},
			{Config: modern, PlanOnly: true, ExpectNonEmptyPlan: false},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/9", ImportStateVerifyIgnore: []string{"public_key"}},
			{Config: strings.Replace(modern, "user =", "username = \"other\"\n  user =", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Conflicting SSH users")},
			{Config: strings.Replace(modern, `public_key = "ssh-ed25519 mock"`, "", 1), PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != 1 || installed {
		t.Fatal("changing the SSH user alias recreated a key or left a key installed")
	}
}
