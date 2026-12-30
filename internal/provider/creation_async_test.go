package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const asyncProcessPath = "/api/orgs/test/servers/11/background-processes/88"
const asyncProcessReply = `{"data":{"type":"backgroundProcesses","id":"88","attributes":{"command":"work","user":"forge","processes":2,"status":"stopped"}}}`
const asyncProcessConfig = `{"organization":"test","server_id":11,"name":"queue","command":"work","user":"forge","processes":2,"config":"fixture","running":true}`
const asyncProcessBody = `{"name":"queue","config":"fixture"}`
const asyncSiteRead = "/api/orgs/test/sites/22?include=tags"
const asyncSiteReply = `{"data":{"type":"sites","id":"22","attributes":{"name":"app.test","type":"php","status":"installed","deployment_retention":10},"relationships":{"server":{"data":{"type":"servers","id":"11"}}}}}`
const asyncSiteConfig = `{"organization":"test","server_id":11,"name":"app.test","type":"php","deployment_retention":5}`

// A contradictory resource in an asynchronous acknowledgement must not
// authorize a follow-up action. No response attributes are authoritative here.
func TestAsyncUpdateConflict(t *testing.T) {
	for _, tc := range []struct {
		kind, name, input, create, get, put, body, read string
		id                                              int64
		phase                                           confirmationPhase
	}{
		{"sites", "site", asyncSiteConfig, "/api/orgs/test/servers/11/sites", asyncSiteRead, testForgeSitePath, `{"deployment_retention":5}`, asyncSiteReply, 22, pendingAction},
		{"backgroundProcesses", "server_background_process", asyncProcessConfig, "/api/orgs/test/servers/11/background-processes", asyncProcessPath, asyncProcessPath, asyncProcessBody, asyncProcessReply, 88, pendingSupervisor},
	} {
		for _, code := range []int{200, 202} {
			t.Run(fmt.Sprintf("%s/%d", tc.name, code), func(t *testing.T) {
				var stage atomic.Int32
				serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					switch step := stage.Add(1); {
					case step == 1 && req.Method == "POST" && req.URL.RequestURI() == tc.create:
						writeJSONAPI(w, 202, fmt.Sprint(tc.id), tc.kind, nil)
					case (step == 2 || step == 5) && req.Method == "GET" && req.URL.RequestURI() == tc.get:
						_, _ = io.WriteString(w, tc.read)
					case step == 3 && req.Method == "PUT" && req.URL.RequestURI() == tc.put:
						requireSiteBody(t, req, tc.body)
						writeJSONAPI(w, code, fmt.Sprint(tc.id+1), tc.kind, map[string]any{"name": "foreign-value", "config": "foreign-value"})
					case (step == 4 || step == 6) && req.Method == "GET" && req.URL.RequestURI() == tc.get:
						w.WriteHeader(404)
					default:
						t.Errorf("unexpected follow-up at step %d: %s %s", step, req.Method, req.URL)
						w.WriteHeader(400)
					}
				}))
				read := pendingResourceReads(t, "laravelforge_"+tc.name, tc.input, func(t *testing.T, _ tfprotov6.ProviderServer, applied *tfprotov6.ApplyResourceChangeResponse) {
					if stage.Load() != 3 || len(applied.Diagnostics) != 1 || applied.Diagnostics[0].Severity != tfprotov6.DiagnosticSeverityWarning {
						t.Fatalf("unexpected writes or diagnostics after conflicting acknowledgement: %v", applied.Diagnostics)
					}
					detail := applied.Diagnostics[0].Detail
					if !strings.Contains(detail, "conflicting") || !strings.Contains(detail, fmt.Sprintf("ID %d", tc.id)) || strings.Contains(detail, "foreign-value") {
						t.Fatal("missing or unsafe warning for conflicting update")
					}
					var private map[string][]byte
					if err := json.Unmarshal(applied.Private, &private); err != nil || string(private[pendingCreationKey]) != string(tc.phase) {
						t.Fatal("missing follow-up confirmation phase")
					}
				})
				var values map[string]tftypes.Value
				if err := read(true, true).As(&values); err != nil || !values["id"].Equal(tftypes.NewValue(tftypes.Number, tc.id)) || values["name"].Equal(tftypes.NewValue(tftypes.String, "foreign-value")) {
					t.Fatal("wrong state after conflicting PUT and missing refresh")
				}
				read(false, false)
				if !read(false, false).IsNull() || stage.Load() != 6 {
					t.Fatal("normal deletion detection did not resume")
				}
			})
		}
	}
}

func TestAsyncUpdateAcceptsJobs(t *testing.T) {
	for _, ack := range []string{"", `{}`, `{"data":null}`, `{"data":{"id":"99","type":"jobs"}}`, `{"data":{"type":"jobs","id":99}}`, `{"data":{"id":"88","type":"backgroundProcesses"}}`} {
		t.Run(ack, func(t *testing.T) {
			r := &backgroundProcessResource{client: serverMockClient(t,
				serverAPIStep{"PUT " + asyncProcessPath, asyncProcessBody, 202, ack},
				serverAPIStep{"GET " + asyncProcessPath, "", 200, asyncProcessReply},
			)}
			p := serverPlan(t, NewServerBackgroundProcessResource(), strings.Replace(asyncProcessConfig, `{"organization"`, `{"id":88,"organization"`, 1))
			var data serverBackgroundProcessResourceModel
			checkServerDiags(t, p.Get(t.Context(), &data))
			if err := r.updateProcess(t.Context(), &data, types.StringValue("fixture")); err != nil {
				t.Fatal(err)
			}
			if data.ID.ValueInt64() != 88 || data.Status.ValueString() != "stopped" {
				t.Fatal("the resource must be read from its original URL")
			}
		})
	}
}

func TestAsyncUpdateConflictKeepsPriorState(t *testing.T) {
	const foreignSite = `{"data":{"type":"sites","id":"23"}}`
	const foreignProcess = `{"data":{"type":"backgroundProcesses","id":"89"}}`
	for _, code := range []int{200, 202} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			site := &siteResource{client: serverMockClient(t,
				serverAPIStep{"GET " + asyncSiteRead, "", 200, asyncSiteReply},
				serverAPIStep{"GET " + asyncSiteRead, "", 200, asyncSiteReply},
				serverAPIStep{"PUT " + testForgeSitePath, `{"deployment_retention":5}`, code, foreignSite},
			)}
			old := serverImport(t, site, "test/11/22")
			update := serverUpdate(t, site, old, asyncSiteConfig)
			if !update.Diagnostics.HasError() || !strings.Contains(update.Diagnostics.Errors()[0].Detail(), "conflicting") || !update.State.Raw.Equal(old.Raw) {
				t.Fatalf("unexpected site update result: %v", update.Diagnostics)
			}
			process := &serverBackgroundProcessResource{backgroundProcessResource{client: serverMockClient(t,
				serverAPIStep{"GET " + asyncProcessPath, "", 200, asyncProcessReply},
				serverAPIStep{"PUT " + asyncProcessPath, asyncProcessBody, code, foreignProcess},
			)}}
			old = serverImport(t, process, "test/11/88")
			plan := strings.Replace(asyncProcessConfig, `{"organization"`, `{"id":88,"organization"`, 1)
			update = serverUpdate(t, process, old, plan, asyncProcessConfig)
			if !update.Diagnostics.HasError() || !strings.Contains(update.Diagnostics.Errors()[0].Detail(), "conflicting") || !update.State.Raw.Equal(old.Raw) {
				t.Fatalf("unexpected process update result: %v", update.Diagnostics)
			}
		})
	}
}

func TestAccAsyncUpdateConflict(t *testing.T) {
	const site = "laravelforge_site.app"
	const supervisor = "laravelforge_server_background_process.queue"
	const config = `
resource "laravelforge_site" "app" {
 organization = "test"
 server_id = 11
 name = "app.test"
 type = "php"
 deployment_retention = 5
}
resource "laravelforge_server_background_process" "queue" {
 organization = "test"
 server_id = 11
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
 config_wo = "only-at-apply"
 config_wo_version = 3
 running = true
}
`
	var mu sync.Mutex
	posts, puts, deletes := map[string]int{}, map[string]int{}, map[string]int{}
	starts := 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.RequestURI()
		switch r.Method + " " + path {
		case "POST /api/orgs/test/servers/11/sites":
			posts[testForgeSitePath]++
			writeJSONAPI(w, 202, "22", "sites", nil)
		case "POST /api/orgs/test/servers/11/background-processes":
			posts[asyncProcessPath]++
			writeJSONAPI(w, 202, "88", "backgroundProcesses", nil)
		case "GET " + asyncSiteRead:
			if deletes[testForgeSitePath] > 0 {
				w.WriteHeader(404)
				return
			}
			reply := asyncSiteReply
			if puts[testForgeSitePath] == 2 {
				reply = strings.Replace(reply, `"deployment_retention":10`, `"deployment_retention":5`, 1)
			}
			_, _ = io.WriteString(w, reply)
		case "GET " + asyncProcessPath:
			if deletes[path] > 0 {
				w.WriteHeader(404)
				return
			}
			reply := asyncProcessReply
			if starts > 0 {
				reply = strings.Replace(reply, "stopped", "running", 1)
			}
			_, _ = io.WriteString(w, reply)
		case "PUT " + testForgeSitePath, "PUT " + asyncProcessPath:
			id, kind, body := "23", "sites", `{"deployment_retention":5}`
			if path == asyncProcessPath {
				id, kind, body = "89", "backgroundProcesses", `{"name":"queue","config":"only-at-apply"}`
			}
			requireSiteBody(t, r, body)
			puts[path]++
			if puts[path] == 1 {
				writeJSONAPI(w, 202, id, kind, map[string]any{"name": "foreign-value", "status": "running"})
				return
			}
			writeJSONAPI(w, 202, "101", "jobs", nil)
		case "POST " + asyncProcessPath + "/actions":
			if puts[asyncProcessPath] != 2 {
				t.Error("attempted to start a process after a conflicting update")
			}
			requireSiteBody(t, r, `{"action":"start"}`)
			starts++
			w.WriteHeader(202)
		case "DELETE " + testForgeSitePath, "DELETE " + asyncProcessPath:
			deletes[path]++
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			w.WriteHeader(400)
		}
	}))
	check := func(attempt int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			checkBoundIDs(map[string]string{site: "22", supervisor: "88"}),
			resource.TestCheckResourceAttr(site, "name", "app.test"),
			resource.TestCheckResourceAttr(supervisor, "name", "queue"),
			resource.TestCheckNoResourceAttr(supervisor, "config_wo"),
			resource.TestCheckResourceAttr(supervisor, "config_wo_version", "3"),
			func(*terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				if posts[testForgeSitePath] != 1 || posts[asyncProcessPath] != 1 || puts[testForgeSitePath] != attempt || puts[asyncProcessPath] != attempt || starts != attempt-1 || len(deletes) > 0 {
					return fmt.Errorf("unexpected creates %v, updates %v, starts %d or deletes %v", posts, puts, starts, deletes)
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: check(1), ExpectNonEmptyPlan: true},
			{RefreshState: true, Check: check(1), ExpectNonEmptyPlan: true},
			{Config: config, Check: check(2), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(site, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(supervisor, plancheck.ResourceActionUpdate),
			}}},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if deletes[testForgeSitePath] != 1 || deletes[asyncProcessPath] != 1 || starts != 1 {
		t.Errorf("unexpected final starts %d or deletes %v", starts, deletes)
	}
}
