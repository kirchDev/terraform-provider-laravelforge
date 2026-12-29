package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

// Persist a refresh while Supervisor still cannot tell us whether the
// accepted action succeeded. A later 404 cannot authorize another POST.
func TestAccPendingProcessRuntime(t *testing.T) {
	const collection = "/api/orgs/test/servers/3/background-processes"
	const process = collection + "/88"
	const address = "laravelforge_server_background_process.process"
	const template = `
resource "laravelforge_server_background_process" "process" {
 organization = "test"
 server_id = 3
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
 running = %t
}
`
	for _, tc := range []struct {
		action, before, after string
		want                  bool
	}{
		{"start", "stopped", "running", true},
		{"stop", "running", "stopped", false},
	} {
		t.Run(tc.action, func(t *testing.T) {
			config := fmt.Sprintf(template, tc.want)
			var mu sync.Mutex
			posts, actions, deletes := 0, 0, 0
			status := tc.before
			setStatus := func(next string) func() { return func() { mu.Lock(); defer mu.Unlock(); status = next } }
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch req.Method + " " + req.URL.RequestURI() {
				case "POST " + collection:
					posts++
					requireSiteBody(t, req, `{"name":"queue","command":"work","user":"forge","processes":2}`)
					writeJSONAPI(w, 202, "88", "backgroundProcesses", nil)
				case "POST " + process + "/actions":
					requireSiteBody(t, req, fmt.Sprintf(`{"action":%q}`, tc.action))
					if status != tc.before {
						t.Errorf("repeat action without a confirmed status, observed %q", status)
					}
					actions++
					if actions == 1 {
						status = "interrupted"
					} else {
						status = tc.after
					}
					w.WriteHeader(202)
				case "GET " + process:
					switch status {
					case "interrupted":
						status = "unknown"
						w.WriteHeader(503)
					case "missing":
						w.WriteHeader(404)
					default:
						writeJSONAPI(w, 200, "88", "backgroundProcesses", map[string]any{"command": "work", "user": "forge", "processes": 2, "status": status, "created_at": "2026-03-01T10:00:00Z", "directory": nil})
					}
				case "DELETE " + process:
					deletes++
					status = "missing"
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			bound := checkBoundIDs(map[string]string{address: "88"})
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: config, Check: bound},
					{RefreshState: true, Check: resource.ComposeAggregateTestCheckFunc(bound, resource.TestCheckResourceAttr(address, "status", "unknown"))},
					{Config: config, PlanOnly: true, PreConfig: setStatus("missing"), ExpectError: regexp.MustCompile("404")},
					{Config: config, PreConfig: setStatus(tc.before), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
						plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
					}}, Check: resource.ComposeAggregateTestCheckFunc(bound, resource.TestCheckResourceAttr(address, "status", tc.after))},
					{Config: config, PlanOnly: true},
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if posts != 1 || actions != 2 || deletes != 1 {
				t.Errorf("unexpected create/action/delete counts %d/%d/%d", posts, actions, deletes)
			}
		})
	}
}

// A complete identity can report genuine replacement drift. Missing
// attributes, including in terminal responses, must not invent that drift.
func TestAccPendingDatabaseIdentity(t *testing.T) {
	const collection = "/api/orgs/test/servers/3/database/schemas"
	const address = "laravelforge_database.db"
	const config = `
resource "laravelforge_database" "db" {
 organization = "test"
 server_id = 3
 name = "app"
}
`
	var mu sync.Mutex
	posts, deletes := 0, 0
	mode := "interrupted"
	setMode := func(next string) func() { return func() { mu.Lock(); defer mu.Unlock(); mode = next } }
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.RequestURI() {
		case "POST " + collection:
			posts++
			requireSiteBody(t, req, `{"name":"app"}`)
			writeJSONAPI(w, 202, "22", "databases", nil)
		case "GET " + collection + "/22":
			switch mode {
			case "interrupted":
				mode = "installing"
				w.WriteHeader(503)
			case "installing", "installed", "removing":
				writeJSONAPI(w, 200, "22", "databases", map[string]any{"status": mode})
			case "id":
				_, _ = fmt.Fprint(w, `{"data":{"type":"databases","id":"22"}}`)
			case "foreign":
				writeJSONAPI(w, 200, "22", "unrelatedRecords", map[string]any{"name": "app", "status": "installed"})
			case "missing":
				w.WriteHeader(404)
			default:
				writeJSONAPI(w, 200, "22", "databases", map[string]any{"name": mode, "status": "installed"})
			}
		case "DELETE " + collection + "/22":
			deletes++
			mode = "missing"
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	bound := resource.ComposeAggregateTestCheckFunc(checkBoundIDs(map[string]string{address: "22"}), resource.TestCheckResourceAttr(address, "name", "app"))
	steps := []resource.TestStep{{Config: config, Check: bound}, {RefreshState: true, Check: bound}}
	for _, tc := range []struct{ mode, message string }{
		{"id", "Incomplete Forge resource"}, {"installed", "Incomplete Forge resource"}, {"removing", "Incomplete Forge resource"},
		{"foreign", "unexpected resource type"}, {"missing", "404"},
	} {
		steps = append(steps, resource.TestStep{Config: config, PlanOnly: true, PreConfig: setMode(tc.mode), ExpectError: regexp.MustCompile(tc.message)})
	}
	expectedPlan := func(mode string, action plancheck.ResourceActionType) resource.TestStep {
		return resource.TestStep{Config: config, PlanOnly: true, ExpectNonEmptyPlan: true, PreConfig: setMode(mode),
			ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, action)}}}
	}
	steps = append(steps,
		expectedPlan("renamed", plancheck.ResourceActionReplace),
		resource.TestStep{RefreshState: true, PreConfig: setMode("app"), Check: bound},
		expectedPlan("missing", plancheck.ResourceActionCreate),
		resource.TestStep{Config: config, PreConfig: setMode("app"), Check: bound},
	)
	resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || deletes != 1 {
		t.Errorf("unexpected create/delete counts %d/%d", posts, deletes)
	}
}
