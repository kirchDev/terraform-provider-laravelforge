package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccSiteScheduledJobResource(t *testing.T) {
	const base = "/api/orgs/test/servers/3/sites/9/scheduled-jobs"
	var mu sync.Mutex
	var n int
	var attrs map[string]any
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		id := fmt.Sprint(n)
		switch r.Method + " " + r.URL.Path {
		case "POST " + base:
			attrs = decodeBody(r)
			if attrs["heartbeat"] != true || attrs["grace_period"] != float64(5) || attrs["site_id"] != nil {
				t.Error("wrong heartbeat options or site scope")
			}
			delete(attrs, "heartbeat")
			delete(attrs, "grace_period")
			if attrs["frequency"] == "hourly" {
				if _, ok := attrs["cron"]; ok {
					t.Error("preset schedule reused an old cron expression")
				}
				attrs["cron"] = "0 * * * *"
				attrs["frequency"] = "Hourly"
			} else {
				attrs["frequency"] = "Custom"
			}
			attrs["status"] = "installed"
			n++
			writeJSONAPI(w, 202, fmt.Sprint(n), "scheduledJobs", attrs)
		case "GET " + base + "/" + id:
			if attrs == nil {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, id, "scheduledJobs", attrs)
		case "GET " + base + "/" + id + "/output":
			writeJSONAPI(w, 200, id, "scheduledJobOutputs", map[string]any{"output": "site job output"})
		case "DELETE " + base + "/" + id:
			attrs = nil
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_site_scheduled_job.backup"
	const cfg = `
resource "laravelforge_site_scheduled_job" "backup" {
  organization = "test"
  server_id    = 3
  site_id      = 9
  name         = "Backup"
  command      = "php artisan backup:run"
  user         = "forge"
  frequency    = "custom"
  cron         = "0 1 * * *"
  heartbeat    = true
  grace_period = 5
}
data "laravelforge_site_scheduled_job" "backup" {
  organization = "test"
  server_id    = 3
  site_id      = 9
  id           = laravelforge_site_scheduled_job.backup.id
}
data "laravelforge_site_scheduled_job_output" "backup" {
  organization     = "test"
  server_id        = 3
  site_id          = 9
  scheduled_job_id = laravelforge_site_scheduled_job.backup.id
}
`
	preset := strings.Replace(strings.Replace(cfg, `frequency    = "custom"`, `frequency    = "hourly"`, 1), `cron         = "0 1 * * *"`, "", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "1"),
				resource.TestCheckResourceAttr(rn, "frequency", "custom"),
				resource.TestCheckResourceAttr("data.laravelforge_site_scheduled_job.backup", "frequency", "Custom"),
				resource.TestCheckResourceAttr("data.laravelforge_site_scheduled_job_output.backup", "output", "site job output"),
			)},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/9/1/true/5"},
			{Config: preset, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "2"),
				resource.TestCheckResourceAttr(rn, "cron", "0 * * * *"),
			)},
			{Config: preset, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
}
