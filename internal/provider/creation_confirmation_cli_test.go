package provider

import (
	"fmt"
	"io"
	"net/http"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

// A successful POST followed by a transient GET must not taint either
// resource. While Forge is still installing, fields such as the database
// name can be absent. Once ready, the site needs one in-place retention PUT.
func TestAccInterruptedDatabaseAndSiteCreation(t *testing.T) {
	const db = "laravelforge_database.test"
	const site = "laravelforge_site.test"
	const config = `
resource "laravelforge_database" "test" {
 organization = "test"
 server_id = 11
 name = "app"
 user = "deployer"
 password_wo = "only-at-create"
 backup_configuration_ids = [18, 19]
}
resource "laravelforge_site" "test" {
 organization = "test"
 server_id = 11
 name = "app.example.test"
 type = "php"
 php_version = "php84"
 deployment_retention = 7
}
`
	const base = "/api/orgs/test/servers/11"
	const dbPath = base + "/database/schemas"
	const sitePath = base + "/sites"
	var mu sync.Mutex
	ready := false
	reads := make(map[string]int)
	posts, puts, deletes := 0, 0, 0
	retention := 3
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		key := r.Method + " " + r.URL.RequestURI()
		switch key {
		case "POST " + dbPath:
			requireSiteBody(t, r, `{"name":"app","user":"deployer","password":"only-at-create","backup_configuration_ids":[18,19]}`)
			posts++
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"data":{"type":"database-schemas","id":"22"}}`)
		case "POST " + sitePath:
			requireSiteBody(t, r, `{"name":"app.example.test","type":"php","php_version":"php84"}`)
			posts++
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"data":{"type":"sites","id":"33"}}`)
		case "GET " + dbPath + "/22", "GET /api/orgs/test/sites/33?include=tags":
			reads[key]++
			if reads[key] == 1 {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			if r.URL.Path == dbPath+"/22" {
				attrs := `{"status":"pending"}`
				if ready {
					attrs = `{"name":"app","status":"installed"}`
				}
				_, _ = fmt.Fprintf(w, `{"data":{"type":"database-schemas","id":"22","attributes":%s}}`, attrs)
				return
			}
			attrs := `{"status":"installing"}`
			if ready {
				attrs = fmt.Sprintf(`{"name":"app.example.test","type":"php","php_version":"php84","status":"installed","deployment_retention":%d}`, retention)
			}
			_, _ = fmt.Fprintf(w, `{"data":{"type":"sites","id":"33","attributes":%s,"relationships":{"server":{"data":{"type":"servers","id":"11"}}}}}`, attrs)
		case "PUT " + sitePath + "/33":
			if !ready {
				t.Error("applied retention before the site was ready")
			}
			requireSiteBody(t, r, `{"deployment_retention":7}`)
			puts++
			retention = 7
			w.WriteHeader(http.StatusNoContent)
		case "DELETE " + dbPath + "/22", "DELETE " + sitePath + "/33":
			if !ready || puts != 1 {
				t.Error("deleted an accepted object before teardown")
			}
			deletes++
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	check := func(expected int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(db, "id", "22"),
			resource.TestCheckResourceAttr(db, "name", "app"),
			resource.TestCheckResourceAttr(db, "user", "deployer"),
			resource.TestCheckResourceAttr(db, "backup_configuration_ids.#", "2"),
			resource.TestCheckNoResourceAttr(db, "password_wo"),
			resource.TestCheckResourceAttr(site, "id", "33"),
			resource.TestCheckResourceAttr(site, "name", "app.example.test"),
			resource.TestCheckResourceAttr(site, "deployment_retention", "7"),
			func(s *terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				for _, address := range []string{db, site} {
					rs := s.RootModule().Resources[address]
					if rs == nil || rs.Primary == nil || rs.Primary.Tainted {
						return fmt.Errorf("%s was lost or tainted", address)
					}
				}
				if posts != 2 || puts != expected || deletes != 0 {
					return fmt.Errorf("unexpected mutations after apply: %d creates, %d updates, %d deletes", posts, puts, deletes)
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: check(0)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, PreConfig: func() { mu.Lock(); ready = true; mu.Unlock() }, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(db, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(site, plancheck.ResourceActionUpdate),
			}}, Check: check(1)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 2 || puts != 1 || deletes != 2 || len(reads) != 2 {
		t.Errorf("want two creates, one retention update and two teardown deletes, got %d/%d/%d, reads %v", posts, puts, deletes, reads)
	}
}

// The template, domain and certificate identities already exist even when
// the read needed before a follow-up action is temporarily unavailable.
func TestAccInterruptedCreationDefersActions(t *testing.T) {
	const process = "laravelforge_server_background_process.test"
	const domain = "laravelforge_site_domain.test"
	const certificate = "laravelforge_ssl_certificate.test"
	const config = `
resource "laravelforge_server_background_process" "test" {
 organization = "test"
 server_id = 11
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
 config_wo = "mock-config"
 config_wo_version = 1
}
resource "laravelforge_site_domain" "test" {
 organization = "test"
 server_id = 11
 site_id = 22
 name = "example.test"
 www_redirect_type = "none"
 enabled = true
}
resource "laravelforge_ssl_certificate" "test" {
 organization = "test"
 server_id = 11
 site_id = 22
 domain_id = 33
 type = "existing"
 enable = true
 existing_certificate_wo = { key = "mock-key", certificate = "mock-chain" }
 existing_certificate_wo_version = 1
}
`
	const processes = "/api/orgs/test/servers/11/background-processes"
	const processPath = processes + "/88"
	const certPath = testCertificatePath + "/99"
	var mu sync.Mutex
	ready := false
	reads := map[string]int{}
	gone := map[string]bool{}
	writes := map[string]int{}
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := req.URL.RequestURI()
		key := req.Method + " " + path
		if req.Method == http.MethodGet {
			reads[path]++
			if gone[path] {
				w.WriteHeader(404)
				return
			}
			if reads[path] == 1 {
				w.WriteHeader(503)
				return
			}
		} else {
			writes[key]++
			if writes[key] != 1 {
				t.Errorf("repeated mutation %s", key)
			}
		}
		switch key {
		case "POST " + processes:
			requireSiteBody(t, req, `{"name":"queue","command":"work","user":"forge","processes":2}`)
			writeJSONAPI(w, 202, "88", "backgroundProcesses", nil)
		case "POST " + testForgeSitePath + "/domains":
			requireSiteBody(t, req, `{"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false}`)
			writeJSONAPI(w, 202, "33", "domainRecords", nil)
		case "POST " + testCertificatePath:
			requireSiteBody(t, req, `{"type":"existing","enable":true,"existing":{"key":"mock-key","certificate":"mock-chain"}}`)
			writeJSONAPI(w, 202, "99", "certificates", nil)
		case "GET " + processPath:
			status := "installing"
			if ready {
				status = "running"
			}
			writeJSONAPI(w, 200, "88", "backgroundProcesses", map[string]any{"status": status, "command": "work", "user": "forge", "processes": 2})
		case "GET " + testDomainPath:
			status := "connecting"
			if ready {
				status = "disabled"
			}
			if writes["POST "+testDomainPath+"/actions"] > 0 {
				status = "enabled"
			}
			writeJSONAPI(w, 200, "33", "domainRecords", map[string]any{"name": "example.test", "status": status, "type": "alias", "www_redirect_type": "none", "allow_wildcard_subdomains": false})
		case "GET " + certPath:
			status := "installing"
			if ready {
				status = "installed"
			}
			writeJSONAPI(w, 200, "99", "certificates", map[string]any{"type": "existing", "status": status, "active": writes["POST "+certPath+"/actions"] > 0})
		case "PUT " + processPath:
			if !ready {
				t.Error("premature Supervisor update")
			}
			requireSiteBody(t, req, `{"name":"queue","config":"mock-config"}`)
			w.WriteHeader(202)
		case "POST " + testDomainPath + "/actions", "POST " + certPath + "/actions":
			if !ready {
				t.Error("premature activation")
			}
			requireSiteBody(t, req, `{"action":"enable"}`)
			w.WriteHeader(202)
		case "DELETE " + processPath, "DELETE " + testDomainPath, "DELETE " + certPath:
			if !ready || len(writes) < 7 {
				t.Error("deleted an object before teardown")
			}
			gone[path] = true
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s", key)
			w.WriteHeader(400)
		}
	}))
	check := func(expected int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			resource.TestCheckResourceAttr(process, "id", "88"),
			resource.TestCheckResourceAttr(process, "config_wo_version", "1"),
			resource.TestCheckNoResourceAttr(process, "config_wo"),
			resource.TestCheckResourceAttr(domain, "id", "33"),
			resource.TestCheckResourceAttr(certificate, "id", "99"),
			resource.TestCheckResourceAttr(certificate, "existing_certificate_wo_version", "1"),
			resource.TestCheckNoResourceAttr(certificate, "existing_certificate_wo.key"),
			func(s *terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				for _, address := range []string{process, domain, certificate} {
					rs := s.RootModule().Resources[address]
					if rs == nil || rs.Primary == nil || rs.Primary.Tainted {
						return fmt.Errorf("%s was lost or tainted", address)
					}
				}
				if len(writes) != expected || len(gone) != 0 {
					return fmt.Errorf("unexpected writes: %v", writes)
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: check(3)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, PreConfig: func() { mu.Lock(); ready = true; mu.Unlock() }, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(process, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(domain, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(certificate, plancheck.ResourceActionUpdate),
			}}, Check: check(6)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if len(writes) != 9 || len(gone) != 3 {
		t.Errorf("expected three creates, three follow-ups and three teardown deletes, got %v", writes)
	}
}
