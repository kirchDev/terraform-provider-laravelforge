package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	tfresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// Override the deadline on this test provider only. The real CLI still drives
// the provider through the same protocol and transport as a normal create.
type slowServerProvider struct {
	provider.Provider
	timeout time.Duration
}

func (p *slowServerProvider) Resources(context.Context) []func() tfresource.Resource {
	return []func() tfresource.Resource{
		func() tfresource.Resource { return &serverResource{provisionTimeout: p.timeout} },
	}
}

func TestAccServerProvisioningDeadline(t *testing.T) {
	const address = "laravelforge_server.test"
	const config = `
resource "laravelforge_server" "test" {
 organization = "test"
 name = "api"
 type = "web"
 cloud_provider = "aws"
 ubuntu_version = "24.04"
 aws = { region_id = "region", size_id = "small", disk_size = 20 }
 timezone = "Europe/Berlin"
}
`
	var mu sync.Mutex
	ready := false
	zone := "UTC"
	posts, puts, deletes := 0, 0, 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/orgs/test/servers":
			posts++
			requireSiteBody(t, r, pendingServerBody)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, pendingServerResponse)
		case pendingServerGet:
			if !ready {
				_, _ = io.WriteString(w, pendingServerResponse)
				return
			}
			_, _ = fmt.Fprintf(w, `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"aws","type":"web","ubuntu_version":null,"is_ready":true,"timezone":%q}}}`, zone)
		case "PUT /api/orgs/test/servers/9":
			if !ready {
				t.Error("updated server before it was ready")
			}
			puts++
			requireSiteBody(t, r, `{"timezone":"Europe/Berlin"}`)
			zone = "Europe/Berlin"
			w.WriteHeader(http.StatusNoContent)
		case "DELETE /api/orgs/test/servers/9":
			deletes++
			if !ready || puts != 1 {
				t.Error("deleted server before test teardown")
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	check := func(expectedReady bool, writes int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(address, "id", "9"),
			resource.TestCheckResourceAttr(address, "ubuntu_version", "24.04"),
			resource.TestCheckResourceAttr(address, "timezone", "Europe/Berlin"),
			resource.TestCheckResourceAttr(address, "is_ready", fmt.Sprint(expectedReady)),
			func(s *terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				rs := s.RootModule().Resources[address]
				if rs == nil || rs.Primary == nil || rs.Primary.Tainted {
					return fmt.Errorf("accepted server was lost or marked for replacement")
				}
				if posts != 1 || puts != writes || deletes != 0 {
					return fmt.Errorf("unexpected mutations after apply: %d creates, %d updates, %d deletes", posts, puts, deletes)
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"laravelforge": providerserver.NewProtocol6WithError(&slowServerProvider{Provider: New("test")(), timeout: time.Nanosecond}),
		},
		Steps: []resource.TestStep{
			{Config: config, Check: check(false, 0)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, PreConfig: func() { mu.Lock(); ready = true; mu.Unlock() }, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate)}}, Check: check(true, 1)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || puts != 1 || deletes != 1 {
		t.Errorf("expected exactly one create, one deferred update and one teardown delete, got %d/%d/%d", posts, puts, deletes)
	}
}

// A provisioning timeout must never turn a later ready read into a destroy
// and create. Two pending responses precede the deadline. The next plan
// observes the same server ready, with no configuration changes.
func TestAccServerProvisioningDeadlineNoChanges(t *testing.T) {
	const address = "laravelforge_server.probe"
	const config = `
resource "laravelforge_server" "probe" {
 organization = "test"
 name = "web-1"
 type = "app"
 cloud_provider = "hetzner"
 ubuntu_version = "26.04"
 hetzner = { region_id = "fsn1", size_id = "cx21", network_id = 12 }
}
`
	var mu sync.Mutex
	ready := false
	posts, reads, deletes := 0, 0, 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.RequestURI() {
		case "POST /api/orgs/test/servers":
			posts++
			requireSiteBody(t, r, `{"name":"web-1","provider":"hetzner","type":"app","ubuntu_version":"26.04","hetzner":{"region_id":"fsn1","size_id":"cx21","network_id":12},"add_key_to_source_control":false}`)
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"data":{"type":"servers","id":"11","attributes":{"id":11,"is_ready":false}}}`)
		case "GET /api/orgs/test/servers/11?include=tags":
			reads++
			_, _ = fmt.Fprintf(w, `{"data":{"type":"servers","id":"11","attributes":{"id":11,"name":"web-1","provider":"hetzner","type":"app","ubuntu_version":"26.04","region":"fsn1","size":"cx21","is_ready":%t}}}`, ready)
		case "DELETE /api/orgs/test/servers/11":
			deletes++
			if !ready {
				t.Error("deleted a provisioning server")
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	check := func(expected bool) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(address, "id", "11"),
			resource.TestCheckResourceAttr(address, "is_ready", fmt.Sprint(expected)),
			resource.TestCheckResourceAttr(address, "region", "fsn1"),
			func(s *terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				rs := s.RootModule().Resources[address]
				if rs == nil || rs.Primary == nil || rs.Primary.Tainted {
					return fmt.Errorf("server ID 11 was lost or tainted")
				}
				if posts != 1 || reads < 2 || deletes != 0 {
					return fmt.Errorf("expected 1 POST, at least 2 reads and no DELETE before cleanup, got %d/%d/%d", posts, reads, deletes)
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
			"laravelforge": providerserver.NewProtocol6WithError(&slowServerProvider{Provider: New("test")(), timeout: 1500 * time.Millisecond}),
		},
		Steps: []resource.TestStep{
			{Config: config, Check: check(false)},
			{Config: config, PreConfig: func() { mu.Lock(); ready = true; mu.Unlock() }, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}, Check: check(true)},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 || deletes != 1 {
		t.Errorf("expected one create and only the teardown delete, got %d/%d", posts, deletes)
	}
}

func TestAccServerDestroyWhileProvisioning(t *testing.T) {
	const config = `
resource "laravelforge_server" "probe" {
  organization = "test"
  name = "api"
  type = "web"
  cloud_provider = "custom"
  ubuntu_version = "24.04"
  custom = { ip_address = "192.0.2.27", ssh_port = 22 }
}
`
	const body = `{"name":"api","type":"web","provider":"custom","ubuntu_version":"24.04","custom":{"ip_address":"192.0.2.27","ssh_port":22},"add_key_to_source_control":false}`
	const pending = `{"data":{"type":"servers","id":"9","attributes":{"id":9,"name":"api","provider":"custom","type":"web","is_ready":false}}}`
	for _, cause := range []string{"deadline", "unavailable"} {
		t.Run(cause, func(t *testing.T) {
			var mu sync.Mutex
			posts, reads, deletes := 0, 0, 0
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch req.Method + " " + req.URL.RequestURI() {
				case "POST /api/orgs/test/servers":
					posts++
					requireSiteBody(t, req, body)
					w.WriteHeader(202)
					_, _ = io.WriteString(w, pending)
				case pendingServerGet:
					reads++
					if cause == "unavailable" && reads == 1 {
						w.WriteHeader(503)
						return
					}
					_, _ = io.WriteString(w, pending)
				case "DELETE /api/orgs/test/servers/9":
					deletes++
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			const address = "laravelforge_server.probe"
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: map[string]func() (tfprotov6.ProviderServer, error){
					"laravelforge": providerserver.NewProtocol6WithError(&slowServerProvider{Provider: New("test")(), timeout: 1500 * time.Millisecond}),
				},
				Steps: []resource.TestStep{
					{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
						resource.TestCheckResourceAttr(address, "id", "9"),
						resource.TestCheckResourceAttr(address, "is_ready", "false"),
					)},
					{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
					{Config: config, Destroy: true},
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if posts != 1 || reads < 2 || deletes != 1 {
				t.Fatalf("expected one creation, confirmation and removal, got POST %d GET %d DELETE %d", posts, reads, deletes)
			}
		})
	}
}
