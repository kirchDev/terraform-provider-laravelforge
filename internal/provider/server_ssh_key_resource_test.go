package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccServerSSHKeyResource drives laravelforge_server_ssh_key through create
// → import against a mock that answers the create with 202 Accepted and no
// body, as the live API does. public_key is write-only, so import ignores it.
func TestAccServerSSHKeyResource(t *testing.T) {
	newMockForge(t, mockOpts{
		typeName:    "sshKeys",
		asyncCreate: true,
		defaults: map[string]any{
			"status":     "installing",
			"created_at": "2026-12-12T00:00:00Z",
		},
	})

	const rn = "laravelforge_server_ssh_key.test"
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config: `
resource "laravelforge_server_ssh_key" "test" {
  organization = "kirchdev"
  server_id    = 1
  name         = "deploy"
  username     = "forge"
  public_key   = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAITestKey deploy@example.test"
}
`,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "id", "1"),
					resource.TestCheckResourceAttr(rn, "name", "deploy"),
					resource.TestCheckResourceAttr(rn, "status", "installing"),
				),
			},
			{
				ResourceName:            rn,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"public_key"},
				ImportStateIdFunc:       importIDFunc(rn, "organization", "server_id", "id"),
			},
		},
	})
}
