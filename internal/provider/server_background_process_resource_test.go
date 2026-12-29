package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccServerBackgroundProcess(t *testing.T) {
	const base = "/api/orgs/test/servers/3/background-processes"
	var mu sync.Mutex
	var n, updates int
	var actions []string
	var attrs map[string]any
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := fmt.Sprint(n)
		switch r.Method + " " + r.URL.Path {
		case "POST " + base:
			attrs = decodeBody(r)
			if attrs["config"] != nil || attrs["config_wo"] != nil || attrs["name"] != "queue" {
				t.Error("invalid process template POST")
			}
			delete(attrs, "name")
			attrs["status"] = "running"
			n++
			writeJSONAPI(w, 202, fmt.Sprint(n), "backgroundProcesses", attrs)
		case "PUT " + base + "/" + id:
			body := decodeBody(r)
			updates++
			if len(body) != 2 || body["name"] != "queue" || body["config"] != fmt.Sprintf("mock-config-%d", updates) {
				t.Error("invalid supervisor PUT")
			}
			w.WriteHeader(202)
		case "POST " + base + "/" + id + "/actions":
			body := decodeBody(r)
			action := fmt.Sprint(body["action"])
			if len(body) != 1 || action != "start" && action != "stop" {
				t.Error("unexpected process action")
				w.WriteHeader(422)
				return
			}
			actions = append(actions, action)
			if action == "start" {
				attrs["status"] = "running"
			} else {
				attrs["status"] = "stopped"
			}
			w.WriteHeader(202)
		case "GET " + base + "/" + id:
			if attrs == nil {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, id, "backgroundProcesses", attrs)
		case "GET " + base + "/" + id + "/log":
			writeJSONAPI(w, 200, id, "backgroundProcessLogs", map[string]any{"content": "process log"})
		case "DELETE " + base + "/" + id:
			attrs = nil
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_server_background_process.queue"
	const cfg = `
resource "laravelforge_server_background_process" "queue" {
  organization = "test"
  server_id    = 3
  name         = "queue"
  command      = "php artisan queue:work"
  user         = "forge"
  processes    = 2
  %s
}
data "laravelforge_server_background_process_log" "queue" {
  organization          = "test"
  server_id             = 3
  background_process_id = laravelforge_server_background_process.queue.id
}
`
	custom := func(version int) string {
		return fmt.Sprintf(cfg, fmt.Sprintf("config_wo = \"mock-config-%d\"\n  config_wo_version = %d", version, version))
	}
	clean := fmt.Sprintf(cfg, "")
	directory := fmt.Sprintf(cfg, `directory = "/app"`)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: custom(1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "1"),
				resource.TestCheckNoResourceAttr(rn, "config_wo"),
				resource.TestCheckResourceAttr("data.laravelforge_server_background_process_log.queue", "content", "process log"),
			)},
			{Config: strings.Replace(custom(1), "mock-config-1", "no-change", 1), PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: custom(2), Check: resource.TestCheckResourceAttr(rn, "id", "1")},
			{Config: strings.Replace(custom(2), "processes    = 2", "processes    = 2\n  running = false", 1), Check: resource.TestCheckResourceAttr(rn, "status", "stopped")},
			{Config: strings.Replace(custom(2), "processes    = 2", "processes    = 2\n  running = true", 1), Check: resource.TestCheckResourceAttr(rn, "status", "running")},
			{Config: custom(2), Check: resource.TestCheckNoResourceAttr(rn, "running")},
			{Config: clean, Check: resource.TestCheckResourceAttr(rn, "id", "2")},
			{Config: directory, Check: resource.TestCheckResourceAttr(rn, "id", "3")},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/3", ImportStateVerifyIgnore: []string{"name"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if n != 3 || updates != 2 || attrs != nil || strings.Join(actions, ",") != "stop,start" {
		t.Errorf("unexpected final process lifecycle: creates=%d updates=%d", n, updates)
	}
}
