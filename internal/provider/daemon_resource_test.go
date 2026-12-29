package provider

import (
	"fmt"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// TestAccDaemonResource drives laravelforge_daemon through create → replacement →
// import. Forge uses the "background-processes" endpoint. The count is
// a creation option, so a change must create a new process ID.
func TestAccDaemonResource(t *testing.T) {
	mock := newMockForge(t, mockOpts{
		typeName: "backgroundProcesses",
		defaults: map[string]any{
			"status":     "running",
			"created_at": "2026-06-07T00:00:00Z",
		},
	})

	const rn = "laravelforge_daemon.test"
	cfg := func(processes int) string {
		return fmt.Sprintf(`
resource "laravelforge_daemon" "test" {
  organization = "kirchdev"
  server_id    = 1
  command      = "php artisan queue:work"
  user         = "forge"
  directory    = "/home/forge/app"
  processes    = %d
}
`, processes)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{ // create
				Config: cfg(1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "command", "php artisan queue:work"),
					resource.TestCheckResourceAttr(rn, "user", "forge"),
					resource.TestCheckResourceAttr(rn, "processes", "1"),
					resource.TestCheckResourceAttr(rn, "id", "1"),
				),
			},
			{ // processes is not accepted by PUT
				Config: cfg(3),
				Check:  resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "processes", "3"), resource.TestCheckResourceAttr(rn, "id", "2")),
			},
			{ // import: organization/server_id/daemon_id
				ResourceName:      rn,
				ImportState:       true,
				ImportStateVerify: true,
				ImportStateIdFunc: importIDFunc(rn, "organization", "server_id", "id"),
			},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	for _, request := range mock.requests {
		if strings.HasPrefix(request, "PUT ") {
			t.Errorf("unexpected in-place process count change: %s", request)
		}
	}
}
