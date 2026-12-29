package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

const pendingServerInput = `{"organization":"test","name":"api","type":"web","cloud_provider":"aws","ubuntu_version":"24.04","aws":{"region_id":"region","size_id":"small","disk_size":20},"timezone":"Europe/Berlin"}`
const pendingServerBody = `{"name":"api","type":"web","provider":"aws","ubuntu_version":"24.04","aws":{"region_id":"region","size_id":"small","disk_size":20},"add_key_to_source_control":false}`
const pendingServerResponse = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"aws","type":"web","is_ready":false,"timezone":"UTC"}}}`
const pendingServerGet = "GET /api/orgs/test/servers/9?include=tags"

func TestServerTransientReadAfterAcceptedCreate(t *testing.T) {
	r := &serverResource{client: serverMockClient(t,
		serverAPIStep{"POST /api/orgs/test/servers", pendingServerBody, 202, pendingServerResponse},
		serverAPIStep{pendingServerGet, "", 503, `{"message":"upstream unavailable"}`},
		serverAPIStep{pendingServerGet, "", 200, pendingServerResponse},
	)}
	created := serverCreate(t, r, pendingServerInput)
	checkServerDiags(t, created.Diagnostics)
	if created.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("expected a pending server warning: %v", created.Diagnostics)
	}
	for _, refresh := range []bool{false, true} {
		state := created.State
		if refresh {
			read := resource.ReadResponse{State: state}
			r.Read(t.Context(), resource.ReadRequest{State: state}, &read)
			checkServerDiags(t, read.Diagnostics)
			state = read.State
		}
		var m serverResourceModel
		checkServerDiags(t, state.Get(t.Context(), &m))
		if m.ID.ValueInt64() != 9 || !m.IsReady.Equal(types.BoolValue(false)) || m.UbuntuVersion.ValueString() != "24.04" || m.Timezone.ValueString() != "Europe/Berlin" || m.AWS.IsNull() {
			t.Fatalf("lost provisioning inputs or accepted ID (refresh=%t)", refresh)
		}
	}
}

func TestServerConfirmationAfterNonReadyRead(t *testing.T) {
	for _, code := range []int{401, 403, 501, 520, 526, 599} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			r := &serverResource{client: serverMockClient(t,
				serverAPIStep{"POST /api/orgs/test/servers", pendingServerBody, 202, pendingServerResponse},
				serverAPIStep{pendingServerGet, "", 200, pendingServerResponse},
				serverAPIStep{pendingServerGet, "", code, `{"message":"private-detail"}`},
			)}
			created := serverCreate(t, r, pendingServerInput)
			if code < 500 {
				if !created.State.Raw.IsNull() || !created.Diagnostics.HasError() || !strings.Contains(created.Diagnostics.Errors()[0].Detail(), "import test/9") {
					t.Fatalf("unexpected binding or missing import advice: %v", created.Diagnostics)
				}
				return
			}
			checkServerDiags(t, created.Diagnostics)
			var m serverResourceModel
			checkServerDiags(t, created.State.Get(t.Context(), &m))
			if m.ID.ValueInt64() != 9 || !m.IsReady.Equal(types.BoolValue(false)) || created.Diagnostics.WarningsCount() != 1 {
				t.Fatal("an interrupted confirmation lost the accepted server")
			}
		})
	}
}

func TestProvisioningRemovalFromSparseImport(t *testing.T) {
	// A stalled server may acquire provider and role fields after import.
	// Its scoped ID, JSON:API type and explicit readiness must still agree.
	const sparse = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"is_ready":false}}}`
	r := &serverResource{client: serverMockClient(t,
		serverAPIStep{pendingServerGet, "", 200, sparse},
		serverAPIStep{pendingServerGet, "", 200, pendingServerResponse},
		serverAPIStep{"DELETE /api/orgs/test/servers/9", "", 204, ""},
	)}
	state := serverImport(t, r, "test/9")
	resp := resource.DeleteResponse{State: state}
	r.Delete(t.Context(), resource.DeleteRequest{State: state}, &resp)
	checkServerDiags(t, resp.Diagnostics)
}

func TestProvisioningRemovalRequiresFreshProof(t *testing.T) {
	const pending = `{"organization":"test","id":9,"name":"api","cloud_provider":"aws","type":"web","is_ready":false,"preserve_at_provider":true}`
	for _, tc := range []struct {
		name  string
		code  int
		reply string
	}{
		{"unavailable", 503, ""},
		{"missing", 404, ""},
		{"denied", 403, ""},
		{"malformed", 200, `{"data":false}`},
		{"wrong ID", 200, strings.Replace(pendingServerResponse, `"id":"9"`, `"id":"8"`, 1)},
		{"missing attribute ID", 200, strings.Replace(pendingServerResponse, `"id":9,`, "", 1)},
		{"wrong attribute ID", 200, strings.Replace(pendingServerResponse, `"id":9`, `"id":8`, 1)},
		{"wrong resource", 200, strings.Replace(pendingServerResponse, `"servers"`, `"sites"`, 1)},
		{"missing resource type", 200, strings.Replace(pendingServerResponse, `"type":"servers",`, "", 1)},
		{"missing provider", 200, strings.Replace(pendingServerResponse, `"provider":"aws",`, "", 1)},
		{"missing server type", 200, strings.Replace(pendingServerResponse, `"type":"web",`, "", 1)},
		{"different provider", 200, strings.Replace(pendingServerResponse, `"aws"`, `"custom"`, 1)},
		{"different server type", 200, strings.Replace(pendingServerResponse, `"web"`, `"database"`, 1)},
		{"readiness missing", 200, strings.Replace(pendingServerResponse, `"is_ready":false,`, "", 1)},
		{"now ready", 200, strings.Replace(pendingServerResponse, "false", "true", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &serverResource{client: serverMockClient(t, serverAPIStep{pendingServerGet, "", tc.code, tc.reply})}
			p := serverPlan(t, r, pending)
			state := tfsdk.State(p)
			resp := resource.DeleteResponse{State: state}
			r.Delete(t.Context(), resource.DeleteRequest{State: state}, &resp)
			if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Unable to confirm provisioning server for removal" || !resp.State.Raw.Equal(state.Raw) {
				t.Fatalf("expected a safe deletion error and preserved binding, got %v", resp.Diagnostics)
			}
		})
	}
}

func TestServerCreationPermanentErrors(t *testing.T) {
	for _, tc := range []struct {
		name       string
		postStatus int
		post       string
		readStatus int
		read       string
	}{
		{"rejected", 422, `{"message":"private-detail"}`, 0, ""},
		{"missing id", 202, `{"data":{"type":"servers","attributes":{"id":9}}}`, 0, ""},
		{"zero id", 202, `{"data":{"type":"servers","id":"0"}}`, 0, ""},
		{"invalid attribute id", 202, `{"data":{"type":"servers","id":"9","attributes":{"id":0}}}`, 0, ""},
		{"wrong type", 202, `{"data":{"type":"sites","id":"9"}}`, 0, ""},
		{"inconsistent id", 202, `{"data":{"type":"servers","id":"9","attributes":{"id":10}}}`, 0, ""},
		{"unauthorized", 202, pendingServerResponse, 401, `{"message":"private-detail"}`},
		{"missing readiness", 202, pendingServerResponse, 200, `{"data":{"id":"9","type":"servers","attributes":{"id":9}}}`},
		{"null readiness", 202, pendingServerResponse, 200, `{"data":{"id":"9","type":"servers","attributes":{"id":9,"is_ready":null}}}`},
		{"missing read type", 202, pendingServerResponse, 200, `{"data":{"id":"9","attributes":{"id":9,"is_ready":true}}}`},
		{"missing attribute id", 202, pendingServerResponse, 200, `{"data":{"id":"9","type":"servers","attributes":{"is_ready":true}}}`},
		{"foreign read", 202, pendingServerResponse, 200, `{"data":{"id":"11","type":"servers","attributes":{"is_ready":false}}}`},
		{"wrong read type", 202, pendingServerResponse, 200, `{"data":{"id":"9","type":"sites","attributes":{"is_ready":false}}}`},
		{"forbidden", 202, pendingServerResponse, 403, `{"message":"private-detail"}`},
		{"invalid representation", 202, pendingServerResponse, 200, `{"data":{"id":"9","attributes":{"is_ready":"private-detail"}}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			steps := []serverAPIStep{{"POST /api/orgs/test/servers", pendingServerBody, tc.postStatus, tc.post}}
			if tc.readStatus != 0 {
				steps = append(steps, serverAPIStep{pendingServerGet, "", tc.readStatus, tc.read})
			}
			r := &serverResource{client: serverMockClient(t, steps...), provisionTimeout: time.Second}
			created := serverCreate(t, r, pendingServerInput)
			if !created.Diagnostics.HasError() || !created.State.Raw.IsNull() || strings.Contains(created.Diagnostics.Errors()[0].Detail(), "private-detail") {
				t.Fatalf("permanent failure did not leave a safe diagnostic and an unbound identity: %v", created.Diagnostics)
			}
		})
	}
}

func TestServerReadDuringProvisioning(t *testing.T) {
	r := &serverResource{client: serverMockClient(t,
		serverAPIStep{"POST /api/orgs/test/servers", pendingServerBody, 202, pendingServerResponse},
		serverAPIStep{pendingServerGet, "", 404, ""},
	), provisionTimeout: time.Nanosecond}
	created := serverCreate(t, r, pendingServerInput)
	checkServerDiags(t, created.Diagnostics)
	if created.Diagnostics.WarningsCount() != 1 {
		t.Fatal("missing deadline warning")
	}
	read := resource.ReadResponse{State: created.State}
	r.Read(t.Context(), resource.ReadRequest{State: created.State}, &read)
	if !read.Diagnostics.HasError() || !read.State.Raw.Equal(created.State.Raw) {
		t.Fatal("a temporary 404 after acceptance could recreate the server")
	}
	update := serverUpdate(t, r, created.State, strings.Replace(pendingServerInput, "Europe/Berlin", "UTC", 1))
	if !update.Diagnostics.HasError() || !strings.Contains(update.Diagnostics.Errors()[0].Detail(), "still provisioning") {
		t.Fatal("the provider should not update a server before it is ready")
	}
}

func TestServerCancelledConfirmation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &serverResource{client: siteAPIClient(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.RequestURI() {
		case "POST /api/orgs/test/servers":
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, pendingServerResponse)
		case pendingServerGet:
			cancel()
			<-req.Context().Done()
		default:
			t.Errorf("unexpected mutation or read %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})}
	plan := serverPlan(t, r, pendingServerInput)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema, Raw: tftypes.NewValue(plan.Schema.Type().TerraformType(ctx), nil)}}
	r.Create(ctx, resource.CreateRequest{Config: serverConfig(t, r, pendingServerInput), Plan: plan}, &resp)
	checkServerDiags(t, resp.Diagnostics)
	var m serverResourceModel
	checkServerDiags(t, resp.State.Get(t.Context(), &m))
	if resp.Diagnostics.WarningsCount() != 1 || !m.IsReady.Equal(types.BoolValue(false)) || m.ID.ValueInt64() != 9 {
		t.Fatal("cancelled confirmation did not preserve the provisioning server")
	}
}

// Forge represents several create-only values as nullable, including on
// ready servers. Missing values cannot establish a need for replacement.
// A subsequent concrete value must still be visible as drift.
func TestServerReadyNullableProvisioningFields(t *testing.T) {
	const initial = `{"organization":"test","id":9,"name":"api","type":"app","cloud_provider":"aws","ubuntu_version":"24.04","php_version":"php84","database_type":"mysql84","credential_id":7,"is_ready":false}`
	const start = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"aws","type":"app","is_ready":true,`
	const sparse = start + `"credential_id":null,"php_version":null,"database_type":null,"ubuntu_version":null}}}`
	const changed = start + `"credential_id":8,"php_version":"php85","database_type":"mysql9","ubuntu_version":"26.04"}}}`
	r := &serverResource{client: serverMockClient(t,
		serverAPIStep{pendingServerGet, "", 200, sparse},
		serverAPIStep{pendingServerGet, "", 200, sparse},
		serverAPIStep{pendingServerGet, "", 200, changed},
	)}
	state := tfsdk.State(serverPlan(t, r, initial))
	for i := range 3 {
		resp := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		state = resp.State
		var m serverResourceModel
		checkServerDiags(t, state.Get(t.Context(), &m))
		if !m.IsReady.ValueBool() {
			t.Fatal("server is ready")
		}
		if i < 2 {
			if m.UbuntuVersion.ValueString() != "24.04" || m.CredentialID.ValueInt64() != 7 || m.PHPVersion.ValueString() != "php84" || m.DatabaseType.ValueString() != "mysql84" {
				t.Error("a nullable read erased creation settings")
			}
		} else if m.UbuntuVersion.ValueString() != "26.04" || m.CredentialID.ValueInt64() != 8 || m.PHPVersion.ValueString() != "php85" || m.DatabaseType.ValueString() != "mysql9" {
			t.Error("concrete drift was hidden")
		}
	}
}
