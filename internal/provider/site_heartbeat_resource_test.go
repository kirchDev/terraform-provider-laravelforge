package provider

import (
	"fmt"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestAccSiteHeartbeat(t *testing.T) {
	newMockForge(t, mockOpts{
		typeName: "heartbeats",
		defaults: map[string]any{"status": "pending", "ping_url": "private-ping-url"},
		onRead: func(attrs map[string]any) {
			if attrs["frequency"] != float64(-1) {
				attrs["custom_frequency"] = nil
			}
		},
	})
	const rn = "laravelforge_site_heartbeat.monitor"
	const config = `
resource "laravelforge_site_heartbeat" "monitor" {
  organization = "test"
  server_id    = 3
  site_id      = 9
  name         = "monitor"
  grace_period = 5
  %s
}
data "laravelforge_site_heartbeat" "monitor" {
  organization = "test"
  server_id    = 3
  site_id      = 9
  id           = laravelforge_site_heartbeat.monitor.id
}
`
	custom := fmt.Sprintf(config, "frequency = -1\n  custom_frequency = \"0 * * * *\"")
	preset := fmt.Sprintf(config, "frequency = 60")
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: custom, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "1"),
				resource.TestCheckResourceAttr("data.laravelforge_site_heartbeat.monitor", "custom_frequency", "0 * * * *"),
			)},
			{Config: preset, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "1"),
				resource.TestCheckNoResourceAttr(rn, "custom_frequency"),
				resource.TestCheckResourceAttr("data.laravelforge_site_heartbeat.monitor", "frequency", "60"),
			)},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/9/1"},
			{Config: preset, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
}
