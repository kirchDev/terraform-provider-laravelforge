package provider

import (
	"fmt"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccSiteLaravelMaintenance(t *testing.T) {
	const endpoint = "/api/orgs/test/servers/3/sites/9/integrations/laravel-maintenance"
	var mu sync.Mutex
	var enabled bool
	var creates, deletes int
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST " + endpoint:
			if enabled {
				t.Error("maintenance enabled twice")
			}
			creates++
			body := decodeBody(r)
			if len(body) != 2 || body["status"] != float64(503) || body["secret"] != fmt.Sprintf("test-bypass-%d", creates) {
				t.Error("incorrect maintenance request")
			}
			enabled = true
			w.WriteHeader(202)
		case "GET " + endpoint:
			writeJSONAPI(w, 200, "9", "laravelMaintenanceIntegrations", map[string]any{"enabled": enabled, "laravel_installed": true, "status": nil})
		case "DELETE " + endpoint:
			deletes++
			enabled = false
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_site_laravel_maintenance.test"
	config := func(version int) string {
		return fmt.Sprintf(`
resource "laravelforge_site_laravel_maintenance" "test" {
  organization      = "test"
  server_id         = 3
  site_id           = 9
  status_code       = 503
  secret_wo         = "test-bypass-%d"
  secret_wo_version = %d
}
data "laravelforge_site_laravel_maintenance" "test" {
  organization = "test"
  server_id    = 3
  site_id      = 9
  depends_on   = [laravelforge_site_laravel_maintenance.test]
}
`, version, version)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: config(1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "enabled", "true"),
				resource.TestCheckNoResourceAttr(rn, "secret_wo"),
				resource.TestCheckNoResourceAttr(rn, "secret"),
				resource.TestCheckResourceAttr("data.laravelforge_site_laravel_maintenance.test", "enabled", "true"),
			)},
			{Config: config(2), Check: resource.TestCheckResourceAttr(rn, "secret_wo_version", "2")},
			{Config: config(2), PlanOnly: true, ExpectNonEmptyPlan: false},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/9/503", ImportStateVerifyIgnore: []string{"secret_wo_version"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if creates != 2 || deletes != 2 || enabled {
		t.Errorf("unexpected maintenance lifecycle: creates=%d deletes=%d", creates, deletes)
	}
}
