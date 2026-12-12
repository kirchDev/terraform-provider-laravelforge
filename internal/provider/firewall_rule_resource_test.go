package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccFirewallRuleResource drives laravelforge_firewall_rule through create →
// import against a mock that answers the create with 202 Accepted and no body,
// as the live API does, so the id has to be resolved from the collection.
func TestAccFirewallRuleResource(t *testing.T) {
	m := newMockForge(t, mockOpts{
		typeName:    "firewallRules",
		asyncCreate: true,
		defaults: map[string]any{
			"status":     "installing",
			"created_at": "2026-12-12T00:00:00Z",
			"updated_at": "2026-12-12T00:00:00Z",
		},
	})
	m.store["1"] = map[string]any{
		"id": 1, "name": "SSH", "type": "allow", "port": "22", "ip_address": "203.0.113.7",
		"status": "installed", "created_at": "2026-12-01T00:00:00Z", "updated_at": "2026-12-01T00:00:00Z",
	}
	m.nextID = 1

	const rn = "laravelforge_firewall_rule.test"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: `
resource "laravelforge_firewall_rule" "test" {
  organization = "kirchdev"
  server_id    = 1
  name         = "SSH"
  type         = "allow"
  port         = "22"
  ip_address   = "203.0.113.7"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "2"),
					resource.TestCheckResourceAttr(rn, "port", "22"),
					resource.TestCheckResourceAttr(rn, "ip_address", "203.0.113.7"),
					resource.TestCheckResourceAttr(rn, "status", "installing"),
				),
			},
			{
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importIDFunc(rn, "organization", "server_id", "id"),
			},
		},
	})
}
