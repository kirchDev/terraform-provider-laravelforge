package provider

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// The ready flag is independent of the status of the subsequent settings PUT.
// A disappearing server cannot be dropped until the next complete, matching
// read. After that, a real deletion should still remove it.
func TestPendingServerSettingsPrivateState(t *testing.T) {
	const ready = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"aws","type":"web","is_ready":true,"timezone":"UTC"}}}`
	for _, code := range []int{200, 403, 422, 503} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			var reads, puts atomic.Int32
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.RequestURI() {
				case "POST /api/orgs/test/servers":
					requireSiteBody(t, req, pendingServerBody)
					w.WriteHeader(202)
					_, _ = io.WriteString(w, pendingServerResponse)
				case "PUT /api/orgs/test/servers/9":
					requireSiteBody(t, req, `{"timezone":"Europe/Berlin"}`)
					puts.Add(1)
					w.WriteHeader(code)
					if code == 200 {
						_, _ = io.WriteString(w, ready)
					}
				case pendingServerGet:
					n := reads.Add(1)
					if code == 200 && n > 1 {
						if n == 2 {
							w.WriteHeader(404)
							return
						}
						n--
					}
					switch n {
					case 1, 7:
						_, _ = io.WriteString(w, ready)
					case 2, 6, 8:
						w.WriteHeader(404)
					case 3:
						w.WriteHeader(403)
					case 4:
						_, _ = io.WriteString(w, strings.Replace(ready, `"servers"`, `"sites"`, 1))
					case 5:
						_, _ = io.WriteString(w, `{"data":{"type":"servers","id":"9","attributes":{"is_ready":true}}}`)
					default:
						t.Error("unexpected GET")
						w.WriteHeader(400)
					}
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			read := pendingResourceReads(t, "laravelforge_server", pendingServerInput, checkPendingServerPlans)
			for range 5 {
				read(true, true)
			}
			var values map[string]tftypes.Value
			if err := read(false, false).As(&values); err != nil || !values["timezone"].Equal(tftypes.NewValue(tftypes.String, "UTC")) {
				t.Fatal("confirmation did not publish actual settings")
			}
			if !read(false, false).IsNull() || puts.Load() != 1 {
				t.Fatal("deletion was hidden or a write was retried")
			}
		})
	}
}

// Both CLIs plan a forced replacement a second time with a null prior state.
// The previous marker is still available here, even for create_before_destroy.
func checkPendingServerPlans(t *testing.T, server tfprotov6.ProviderServer, applied *tfprotov6.ApplyResourceChangeResponse) {
	t.Helper()
	null := &tfprotov6.DynamicValue{JSON: []byte("null")}
	config := &tfprotov6.DynamicValue{JSON: []byte(pendingServerInput)}
	change := &tfprotov6.DynamicValue{JSON: []byte(strings.Replace(pendingServerInput, "Europe/Berlin", "UTC", 1))}
	for _, tc := range []struct {
		name            string
		prior, proposed *tfprotov6.DynamicValue
	}{
		{"update", applied.NewState, change},
		{"delete", applied.NewState, null},
		{"replacement", null, config},
	} {
		plan, err := server.PlanResourceChange(t.Context(), &tfprotov6.PlanResourceChangeRequest{
			TypeName: "laravelforge_server", PriorState: tc.prior, PriorPrivate: applied.Private,
			ProposedNewState: tc.proposed, Config: tc.proposed,
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(plan.Diagnostics) != 1 || plan.Diagnostics[0].Severity != tfprotov6.DiagnosticSeverityError ||
			plan.Diagnostics[0].Summary != "Forge server confirmation required" {
			t.Fatalf("%s plan did not require a confirmed server: %v", tc.name, plan.Diagnostics)
		}
	}
}

func TestConfirmationRequiresIdentity(t *testing.T) {
	const base = "/api/orgs/test"
	const server = base + "/servers/3"
	const assignment = `,"relationships":{"server":{"data":{"type":"servers","id":"3"}}}`
	const org = `{"organization":"test","id":22,`
	const scope = org + `"server_id":3,`
	for _, tc := range []struct {
		name, path, kind, config, attrs, relationship string
		r                                             resource.Resource
	}{
		{"site", base + "/sites/22?include=tags", "sites", scope + `"name":"original","type":"php"}`, `"status":"installed"`, assignment, NewSiteResource()},
		{"database", server + "/database/schemas/22", "databases", scope + `"name":"original"}`, `"status":"installed"`, "", NewDatabaseResource()},
		{"domain", server + "/sites/4/domains/22", "domainRecords", scope + `"site_id":4,"name":"original","www_redirect_type":"none"}`, `"status":"enabled","type":"alias","www_redirect_type":"none"`, "", NewSiteDomainResource()},
		{"ssh_key", server + "/ssh-keys/22", "keys", scope + `"name":"original","username":"forge"}`, `"user":"forge","status":"installed"`, "", NewServerSSHKeyResource()},
		{"template", server + "/nginx/templates/22", "nginxTemplates", scope + `"name":"original","content":"body"}`, `"content":"body"`, "", NewNginxTemplateResource()},
		{"recipe", base + "/recipes/22", "recipes", org + `"name":"original","user":"forge","script":"pwd"}`, `"user":"forge","script":"pwd"`, "", NewRecipeResource()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := func(kind, attrs string) string {
				if attrs != "" {
					attrs = `,"attributes":{` + attrs + "}"
				}
				return fmt.Sprintf(`{"data":{"id":"22","type":%q%s%s}}`, kind, attrs, tc.relationship)
			}
			complete := `"name":"changed",` + tc.attrs
			bodies := []string{
				reply(tc.kind, ""),
				reply(tc.kind, tc.attrs),
				reply(tc.kind, `"name":null,`+tc.attrs),
				reply(tc.kind, `"name":"",`+tc.attrs),
				reply(tc.kind, `"status":"failed"`),
				reply("unrelatedRecords", complete),
				reply(tc.kind, complete),
			}
			steps := make([]serverAPIStep, 0, len(bodies))
			for _, body := range bodies {
				steps = append(steps, serverAPIStep{"GET " + tc.path, "", 200, body})
			}
			var configure resource.ConfigureResponse
			tc.r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: serverMockClient(t, steps...)}, &configure)
			checkServerDiags(t, configure.Diagnostics)
			state := tfsdk.State(serverPlan(t, tc.r, tc.config))
			for i := range bodies {
				resp := resource.ReadResponse{State: state}
				tc.r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
				if i < len(bodies)-1 {
					if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
						t.Errorf("read %d accepted incomplete data or changed the binding", i)
					}
					continue
				}
				checkServerDiags(t, resp.Diagnostics)
				var values map[string]tftypes.Value
				if err := resp.State.Raw.As(&values); err != nil || !values["name"].Equal(tftypes.NewValue(tftypes.String, "changed")) {
					t.Error("genuine drift or a valid representation was ignored")
				}
			}
		})
	}
}

// Membership is a separate endpoint. A missing list cannot evict an
// already confirmed team, even when there is no private marker in state.
func TestTeamMembershipConfirmationScope(t *testing.T) {
	const teamPath = "/api/orgs/test/teams/22"
	const input = `{"organization":"test","name":"Ops","id":22}`
	team := serverAPIStep{"GET " + teamPath, "", 200, `{"data":{"type":"teams","id":"22","attributes":{"name":"Ops"}}}`}
	r := &teamResource{client: serverMockClient(t,
		team, serverAPIStep{"GET " + teamPath + "/members", "", 404, ""},
		team, serverAPIStep{"GET " + teamPath + "/members", "", 403, ""},
		team, serverAPIStep{"GET " + teamPath + "/members", "", 200, `{"data":[]}`},
		serverAPIStep{"GET " + teamPath, "", 404, ""},
	)}
	state := tfsdk.State(serverPlan(t, r, input))
	for range 2 {
		resp := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
		if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
			t.Fatal("missing or inaccessible membership list was interpreted as a missing team")
		}
	}
	for _, gone := range []bool{false, true} {
		resp := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
		checkServerDiags(t, resp.Diagnostics)
		if resp.State.Raw.IsNull() != gone {
			t.Fatal("team visibility did not follow its own endpoint")
		}
		state = resp.State
	}
}

func TestProcessWaitsForRuntimeAfterWriting(t *testing.T) {
	const base = "/api/orgs/test/servers/3/background-processes"
	const item = base + "/88"
	const input = `{"organization":"test","server_id":3,"name":"queue","command":"work","user":"forge","processes":2,"config":"fixture","running":true}`
	get := func(status string) serverAPIStep {
		return serverAPIStep{"GET " + item, "", 200, fmt.Sprintf(`{"data":{"type":"backgroundProcesses","id":"88","attributes":{"command":"work","user":"forge","processes":2,"status":%q}}}`, status)}
	}
	mock := serverMockClient(t,
		serverAPIStep{"POST " + base, `{"name":"queue","command":"work","user":"forge","processes":2}`, 202, `{"data":{"id":"88"}}`},
		get("unknown"), get("stopped"),
		serverAPIStep{"PUT " + item, `{"name":"queue","config":"fixture"}`, 202, ""},
		get("unknown"), get("stopped"),
		serverAPIStep{"POST " + item + "/actions", `{"action":"start"}`, 202, ""},
		get("unknown"), get("running"),
	)
	r := &serverBackgroundProcessResource{backgroundProcessResource{client: mock}}
	resp := serverCreate(t, r, input)
	checkServerDiags(t, resp.Diagnostics)
	var m serverBackgroundProcessResourceModel
	checkServerDiags(t, resp.State.Get(t.Context(), &m))
	if m.ID.ValueInt64() != 88 || !m.Running.ValueBool() || m.Status.ValueString() != "running" || m.Config.ValueString() != "fixture" {
		t.Fatal("the resource must wait until the actual status confirms the requested runtime")
	}
}
