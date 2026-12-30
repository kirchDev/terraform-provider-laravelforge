package provider

import (
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

func checkBoundIDs(expected map[string]string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		for addr, id := range expected {
			r := s.RootModule().Resources[addr]
			if r == nil || r.Primary == nil || r.Primary.Tainted || r.Primary.Attributes["id"] != id {
				return fmt.Errorf("%s was lost, tainted or rebound", addr)
			}
		}
		return nil
	}
}

// An incomplete response after a settings PUT does not reveal which fields
// changed. Only a fresh GET may decide whether an update is still needed.
func TestAccServerSettingsRecovery(t *testing.T) {
	const address = "laravelforge_server.recovery"
	const config = `
resource "laravelforge_server" "recovery" {
 organization = "test"
 name = "api"
 type = "web"
 cloud_provider = "aws"
 ubuntu_version = "24.04"
 aws = { region_id = "region", size_id = "small", disk_size = 20 }
 timezone = "Europe/Berlin"
 ip_address = "192.0.2.37"
 private_ip_address = "10.0.0.37"
}
`
	const changes = `{"timezone":"Europe/Berlin","ip_address":"192.0.2.37","private_ip_address":"10.0.0.37"}`
	for _, tc := range []struct {
		name       string
		correction string
	}{{"rejected", changes}, {"propagating", ""}, {"partial", `{"private_ip_address":"10.0.0.37"}`}, {"applied", ""}} {
		t.Run(tc.name, func(t *testing.T) {
			var mu sync.Mutex
			posts, puts, deletes := 0, 0, 0
			missing := false
			timezone, public, private := "UTC", "192.0.2.10", "10.0.0.10"
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch r.Method + " " + r.URL.RequestURI() {
				case "POST /api/orgs/test/servers":
					posts++
					requireSiteBody(t, r, pendingServerBody)
					w.WriteHeader(202)
					_, _ = io.WriteString(w, pendingServerResponse)
				case pendingServerGet:
					if deletes != 0 || missing {
						missing = false
						w.WriteHeader(404)
						return
					}
					writeJSONAPI(w, 200, "9", "servers", map[string]any{"id": 9, "name": "api", "type": "web", "provider": "aws", "is_ready": true, "timezone": timezone, "ip_address": public, "private_ip_address": private})
				case "PUT /api/orgs/test/servers/9":
					puts++
					if puts == 1 {
						requireSiteBody(t, r, changes)
						if tc.name == "rejected" {
							w.WriteHeader(422)
							return
						}
						timezone, public = "Europe/Berlin", "192.0.2.37"
						if tc.name == "propagating" {
							private, missing = "10.0.0.37", true
							writeJSONAPI(w, 200, "9", "servers", map[string]any{"id": 9, "name": "api", "type": "web", "provider": "aws", "is_ready": true, "timezone": timezone, "ip_address": public, "private_ip_address": private})
							return
						}
						if tc.name == "applied" {
							private = "10.0.0.37"
						}
						// Simulate a connection drop after Forge received the entire request.
						panic(http.ErrAbortHandler)
					}
					if puts != 2 || tc.correction == "" {
						t.Error("unexpected repeated settings PUT")
						w.WriteHeader(409)
						return
					}
					requireSiteBody(t, r, tc.correction)
					timezone, public, private = "Europe/Berlin", "192.0.2.37", "10.0.0.37"
					w.WriteHeader(204)
				case "DELETE /api/orgs/test/servers/9":
					deletes++
					w.WriteHeader(204)
				default:
					t.Errorf("unexpected operation %s %s", r.Method, r.URL)
					w.WriteHeader(400)
				}
			}))
			check := func(expected int) resource.TestCheckFunc {
				return resource.ComposeAggregateTestCheckFunc(
					checkBoundIDs(map[string]string{address: "9"}),
					resource.TestCheckResourceAttr(address, "is_ready", "true"),
					resource.TestCheckResourceAttr(address, "ubuntu_version", "24.04"),
					func(*terraform.State) error {
						mu.Lock()
						defer mu.Unlock()
						if posts != 1 || puts != expected || deletes != 0 {
							return fmt.Errorf("unexpected create/update/delete counts %d/%d/%d", posts, puts, deletes)
						}
						return nil
					},
				)
			}
			steps := []resource.TestStep{{Config: config, Check: check(1), ExpectNonEmptyPlan: tc.correction != ""}}
			if tc.name == "rejected" {
				// A plan alone cannot persist a successful read. The binding
				// remains provisional until Core writes the refreshed state.
				steps = append(steps, resource.TestStep{
					Config: config, PlanOnly: true, ExpectError: regexp.MustCompile("404"),
					PreConfig: func() {
						mu.Lock()
						missing = true
						mu.Unlock()
					},
				})
			}
			if tc.correction != "" {
				steps = append(steps, resource.TestStep{Config: config, Check: check(2), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
				}}})
			}
			// A plan alone cannot persist the confirmation. Save the verified
			// refresh before the harness tears down without refreshing.
			steps = append(steps, resource.TestStep{Config: config, PlanOnly: true}, resource.TestStep{RefreshState: true})
			resource.Test(t, resource.TestCase{ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(), Steps: steps})
			mu.Lock()
			defer mu.Unlock()
			expected := 1
			if tc.correction != "" {
				expected++
			}
			if posts != 1 || deletes != 1 || puts != expected || missing {
				t.Errorf("unexpected final counts %d/%d/%d", posts, puts, deletes)
			}
		})
	}
}

// A valid identity with a terminal status is still manageable. The first
// refresh clears the private marker, publishes the status and permits an
// explicit teardown without a replacement plan.
func TestAccTerminalConfirmation(t *testing.T) {
	const process = "laravelforge_server_background_process.failed"
	const balancer = "laravelforge_load_balancer_site.failed"
	const site = "laravelforge_site.failed"
	const database = "laravelforge_database.failed"
	const config = `
resource "laravelforge_server_background_process" "failed" {
 organization = "test"
 server_id = 11
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
}
resource "laravelforge_site" "failed" {
 organization = "test"
 server_id = 11
 name = "app.example.test"
 type = "php"
}
resource "laravelforge_load_balancer_site" "failed" {
 organization = "test"
 server_id = 11
 domain = "balancer.example.test"
 balancing = [{ server_id = 4, weight = 1 }]
}
resource "laravelforge_database" "failed" {
 organization = "test"
 server_id = 11
 name = "app"
}
`
	const base = "/api/orgs/test/servers/11"
	const procPath = base + "/background-processes"
	const databasePath = base + "/database/schemas"
	const sitePath = base + "/sites"
	const getSite = "/api/orgs/test/sites/33?include=tags"
	const getBalancer = "/api/orgs/test/sites/34"
	var mu sync.Mutex
	reads := map[string]int{}
	gone := map[string]bool{}
	posts := 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.RequestURI()
		if r.Method == http.MethodGet {
			if gone[path] {
				w.WriteHeader(404)
				return
			}
			reads[path]++
			if reads[path] == 1 {
				w.WriteHeader(503)
				return
			}
		}
		if r.Method == http.MethodPost {
			posts++
		}
		switch r.Method + " " + path {
		case "POST " + procPath:
			writeJSONAPI(w, 202, "88", "backgroundProcesses", nil)
		case "POST " + sitePath + "/balancer":
			writeJSONAPI(w, 202, "34", "sites", nil)
		case "POST " + sitePath:
			writeJSONAPI(w, 202, "33", "sites", nil)
		case "POST " + databasePath:
			writeJSONAPI(w, 202, "22", "database-schemas", nil)
		case "GET " + procPath + "/88":
			writeJSONAPI(w, 200, "88", "backgroundProcesses", map[string]any{"status": "fatal", "command": "work", "user": "forge", "processes": 2})
		case "GET " + databasePath + "/22":
			writeJSONAPI(w, 200, "22", "database-schemas", map[string]any{"status": "failed", "name": "app"})
		case "GET " + getBalancer:
			_, _ = io.WriteString(w, `{"data":{"type":"sites","id":"34","attributes":{"name":"balancer.example.test","status":"failed"},"relationships":{"server":{"data":{"type":"servers","id":"11"}}}}}`)
		case "GET " + getSite:
			_, _ = io.WriteString(w, `{"data":{"type":"sites","id":"33","attributes":{"name":"app.example.test","type":"php","status":"installed","repository":{"status":"failed"}},"relationships":{"server":{"data":{"type":"servers","id":"11"}}}}}`)
		case "DELETE " + procPath + "/88", "DELETE " + databasePath + "/22", "DELETE " + sitePath + "/33", "DELETE " + sitePath + "/34":
			if path == sitePath+"/34" {
				path = getBalancer
			}
			if path == sitePath+"/33" {
				path = getSite
			}
			if gone[path] || reads[path] < 2 {
				t.Errorf("unexpected deletion %s", path)
			}
			gone[path] = true
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected %s %s", r.Method, path)
			w.WriteHeader(400)
		}
	}))
	bound := checkBoundIDs(map[string]string{process: "88", site: "33", database: "22", balancer: "34"})
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: bound},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(
				bound,
				resource.TestCheckResourceAttr(process, "status", "fatal"),
				resource.TestCheckResourceAttr(balancer, "status", "failed"),
				resource.TestCheckResourceAttr(balancer, "balancing.0.server_id", "4"),
				resource.TestCheckResourceAttr(database, "status", "failed"),
				resource.TestCheckResourceAttr(site, "status", "installed"),
				resource.TestCheckResourceAttr(site, "repository_status", "failed"),
			)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 4 || len(gone) != 4 {
		t.Errorf("expected four creates and four explicit cleanup deletes, got %d and %d", posts, len(gone))
	}
}

// Interrupt only the first GET after each accepted follow-up. Some changes
// are already visible on refresh. The unreadable Supervisor file needs one
// explicit update, and the domain still needs promotion after activation.
func TestAccInterruptedActionConfirmation(t *testing.T) {
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusNotFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			testInterruptedActionConfirmation(t, code)
		})
	}
}

func testInterruptedActionConfirmation(t *testing.T, code int) {
	const site = "laravelforge_site.app"
	const domain = "laravelforge_site_domain.alias"
	const certificate = "laravelforge_ssl_certificate.cert"
	const supervisor = "laravelforge_server_background_process.supervisor"
	const runtime = "laravelforge_server_background_process.runtime"
	const template = `
resource "laravelforge_site" "app" {
 organization = "test"
 server_id = 11
 name = "app.test"
 type = "php"
 deployment_retention = 5
}
resource "laravelforge_site_domain" "alias" {
 organization = "test"
 server_id = 11
 site_id = 22
 name = "example.test"
 www_redirect_type = "none"
 enabled = true
 primary = true
}
resource "laravelforge_ssl_certificate" "cert" {
 organization = "test"
 server_id = 11
 site_id = 22
 domain_id = 33
 type = "existing"
 enable = true
 existing_certificate_wo = { key = "test-key", certificate = "test-chain" }
 existing_certificate_wo_version = 1
}
resource "laravelforge_server_background_process" "supervisor" {
 organization = "test"
 server_id = 11
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
 config_wo = "only-at-apply"
 config_wo_version = 3
}
resource "laravelforge_server_background_process" "runtime" {
 organization = "test"
 server_id = 12
 name = "queue"
 command = "work"
 user = "forge"
 processes = 2
 config = "legacy-config"
 running = true
}
`
	const custom = ` config_wo = "only-at-apply"
 config_wo_version = 3`
	withoutFile := strings.Replace(template, custom, "", 1)
	config := template
	if code == http.StatusNotFound {
		config = strings.Replace(template, custom, ` config = "only-at-apply"`, 1)
	}
	const base = "/api/orgs/test/servers/11"
	const sites = base + "/sites"
	const getSite = "/api/orgs/test/sites/22?include=tags"
	const processes = base + "/background-processes"
	const runtimes = "/api/orgs/test/servers/12/background-processes"
	const procPath = processes + "/88"
	const runPath = runtimes + "/89"
	const certPath = testCertificatePath + "/99"
	var mu sync.Mutex
	creates, actions, interruptions := 0, 0, 0
	failNext := map[string]bool{}
	gone := map[string]bool{}
	putCounts := map[string]int{}
	activated, promoted, enabled, running := false, false, false, false
	retention := 10
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.RequestURI()
		if r.Method == http.MethodGet {
			if gone[path] {
				w.WriteHeader(404)
				return
			}
			if failNext[path] {
				delete(failNext, path)
				interruptions++
				w.WriteHeader(code)
				return
			}
		}
		switch r.Method + " " + path {
		case "POST " + sites:
			creates++
			requireSiteBody(t, r, `{"name":"app.test","type":"php"}`)
			writeJSONAPI(w, 202, "22", "sites", nil)
		case "GET " + getSite:
			_, _ = fmt.Fprintf(w, `{"data":{"type":"sites","id":"22","attributes":{"name":"app.test","type":"php","status":"installed","deployment_retention":%d},"relationships":{"server":{"data":{"type":"servers","id":"11"}}}}}`, retention)
		case "PUT " + testForgeSitePath:
			requireSiteBody(t, r, `{"deployment_retention":5}`)
			actions++
			retention = 5
			failNext[getSite] = true
			w.WriteHeader(204)
		case "POST " + processes, "POST " + runtimes:
			creates++
			requireSiteBody(t, r, `{"name":"queue","command":"work","user":"forge","processes":2}`)
			id := "88"
			if path == runtimes {
				id = "89"
			}
			writeJSONAPI(w, 202, id, "backgroundProcesses", nil)
		case "GET " + procPath, "GET " + runPath:
			id, status := "88", "running"
			if path == runPath {
				id = "89"
				if !running {
					status = "stopped"
				}
			}
			writeJSONAPI(w, 200, id, "backgroundProcesses", map[string]any{"command": "work", "user": "forge", "processes": 2, "status": status})
		case "PUT " + procPath, "PUT " + runPath:
			actions++
			putCounts[path]++
			if path == procPath {
				requireSiteBody(t, r, `{"name":"queue","config":"only-at-apply"}`)
				failNext[path] = putCounts[path] == 1
			} else {
				requireSiteBody(t, r, `{"name":"queue","config":"legacy-config"}`)
			}
			w.WriteHeader(202)
		case "POST " + runPath + "/actions":
			requireSiteBody(t, r, `{"action":"start"}`)
			actions++
			running = true
			failNext[runPath] = true
			w.WriteHeader(202)
		case "POST " + testForgeSitePath + "/domains":
			creates++
			requireSiteBody(t, r, `{"name":"example.test","www_redirect_type":"none","allow_wildcard_subdomains":false}`)
			writeJSONAPI(w, 202, "33", "domainRecords", nil)
		case "GET " + testDomainPath:
			status, kind := "disabled", "alias"
			if enabled {
				status = "enabled"
			}
			if promoted {
				kind = "primary"
			}
			writeJSONAPI(w, 200, "33", "domainRecords", map[string]any{"name": "example.test", "status": status, "type": kind, "www_redirect_type": "none", "allow_wildcard_subdomains": false})
		case "POST " + testDomainPath + "/actions":
			actions++
			if !enabled {
				requireSiteBody(t, r, `{"action":"enable"}`)
				enabled = true
				failNext[testDomainPath] = true
			} else {
				requireSiteBody(t, r, `{"action":"mark-as-primary"}`)
				promoted = true
			}
			w.WriteHeader(202)
		case "POST " + testCertificatePath:
			creates++
			requireSiteBody(t, r, `{"type":"existing","enable":true,"existing":{"key":"test-key","certificate":"test-chain"}}`)
			writeJSONAPI(w, 202, "99", "certificates", nil)
		case "GET " + certPath:
			writeJSONAPI(w, 200, "99", "certificates", map[string]any{"type": "existing", "status": "installed", "active": activated})
		case "POST " + certPath + "/actions":
			actions++
			requireSiteBody(t, r, `{"action":"enable"}`)
			activated = true
			failNext[certPath] = true
			w.WriteHeader(202)
		case "DELETE " + testForgeSitePath, "DELETE " + procPath, "DELETE " + runPath, "DELETE " + certPath, "DELETE " + testDomainPath:
			if path == testForgeSitePath {
				path = getSite
			}
			if !promoted || actions != 8 || gone[path] {
				t.Errorf("unexpected delete %s", path)
			}
			gone[path] = true
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", r.Method, path)
			w.WriteHeader(400)
		}
	}))
	check := func(expected int) resource.TestCheckFunc {
		return resource.ComposeAggregateTestCheckFunc(
			checkBoundIDs(map[string]string{site: "22", domain: "33", certificate: "99", supervisor: "88", runtime: "89"}),
			resource.TestCheckNoResourceAttr(supervisor, "config_wo"),
			resource.TestCheckNoResourceAttr(certificate, "existing_certificate_wo.key"),
			resource.TestCheckResourceAttr(certificate, "existing_certificate_wo_version", "1"),
			resource.TestCheckResourceAttr(runtime, "config", "legacy-config"),
			func(*terraform.State) error {
				mu.Lock()
				defer mu.Unlock()
				if creates != 5 || actions != expected || interruptions != 5 || len(gone) != 0 || putCounts[runPath] != 1 {
					return fmt.Errorf("unexpected creates %d, actions %d, interrupted reads %d, Supervisor PUTs %v or deletes %d", creates, actions, interruptions, putCounts, len(gone))
				}
				return nil
			},
		)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: check(6), ExpectNonEmptyPlan: true},
			{RefreshState: true, Check: check(6), ExpectNonEmptyPlan: true},
			// A GET cannot tell whether the custom file was installed.
			// Its removal still requires replacement, even after refresh.
			{Config: withoutFile, PlanOnly: true, ExpectNonEmptyPlan: true, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(supervisor, plancheck.ResourceActionReplace),
			}}},
			{Config: config, Check: check(8), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(site, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(certificate, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(runtime, plancheck.ResourceActionNoop),
				plancheck.ExpectResourceAction(supervisor, plancheck.ResourceActionUpdate),
				plancheck.ExpectResourceAction(domain, plancheck.ResourceActionUpdate),
			}}},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if creates != 5 || actions != 8 || len(gone) != 5 || putCounts[procPath] != 2 || putCounts[runPath] != 1 {
		t.Errorf("wrong final counts %d/%d/%d/%v", creates, actions, len(gone), putCounts)
	}
}

// Synchronous create endpoints also allocate permanent IDs. Simulate a
// transient detail read for each kind and recover through a normal plan.
func TestAccDirectConfirmationRecovery(t *testing.T) {
	for _, code := range []int{http.StatusServiceUnavailable, http.StatusNotFound} {
		t.Run(http.StatusText(code), func(t *testing.T) {
			testDirectConfirmationRecovery(t, code)
		})
	}
}

func testDirectConfirmationRecovery(t *testing.T, code int) {
	const config = `
resource "laravelforge_nginx_template" "item" {
 organization = "test"
 server_id = 3
 name = "custom"
 content = "location / {}"
}
resource "laravelforge_recipe" "item" {
 organization = "test"
 name = "Inspect"
 user = "forge"
 script = "pwd"
}
resource "laravelforge_team" "item" {
 organization = "test"
 name = "Ops"
}
resource "laravelforge_site_heartbeat" "item" {
 organization = "test"
 server_id = 3
 site_id = 9
 name = "alive"
 frequency = 5
 grace_period = 5
}
resource "laravelforge_org_storage_provider" "item" {
 organization = "test"
 name = "Backups"
 cloud_provider = "s3"
 region = "eu-west-2"
 access_key_wo = "only-at-apply-access"
 secret_key_wo = "only-at-apply-secret"
 credentials_wo_version = 1
}
`
	const base = "/api/orgs/test"
	type record struct {
		name, id, kind string
		attrs          map[string]any
	}
	remote := map[string]record{
		base + "/servers/3/nginx/templates":    {"nginx_template", "20", "nginxTemplates", map[string]any{"name": "custom", "content": "location / {}"}},
		base + "/recipes":                      {"recipe", "21", "recipes", map[string]any{"name": "Inspect", "user": "forge", "script": "pwd"}},
		base + "/teams":                        {"team", "22", "teams", map[string]any{"name": "Ops"}},
		base + "/servers/3/sites/9/heartbeats": {"site_heartbeat", "23", "heartbeats", map[string]any{"name": "alive", "frequency": 5, "grace_period": 5, "status": "beating", "ping_url": "private-url"}},
		base + "/storage-providers":            {"org_storage_provider", "24", "storageProviders", map[string]any{"name": "Backups", "provider": "s3", "region": "eu-west-2"}},
	}
	boundIDs := map[string]string{}
	items := map[string]record{}
	for path, rec := range remote {
		items[path+"/"+rec.id] = rec
		boundIDs["laravelforge_"+rec.name+".item"] = rec.id
	}
	var mu sync.Mutex
	posts, reads, deletes := map[string]int{}, map[string]int{}, map[string]int{}
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		path := r.URL.RequestURI()
		if rec, ok := remote[path]; ok && r.Method == http.MethodPost {
			posts[path]++
			writeJSONAPI(w, 201, rec.id, rec.kind, nil)
			return
		}
		if path == base+"/teams/22/members" && r.Method == http.MethodGet {
			_, _ = io.WriteString(w, `{"data":[]}`)
			return
		}
		rec, ok := items[path]
		if !ok {
			t.Errorf("unexpected path %s", path)
			w.WriteHeader(400)
			return
		}
		switch r.Method {
		case http.MethodGet:
			reads[path]++
			if deletes[path] > 0 {
				w.WriteHeader(404)
				return
			}
			if reads[path] == 1 {
				w.WriteHeader(code)
				return
			}
			writeJSONAPI(w, 200, rec.id, rec.kind, rec.attrs)
		case http.MethodDelete:
			deletes[path]++
			if reads[path] < 2 || deletes[path] != 1 {
				t.Errorf("premature or repeated deletion %s", path)
			}
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected mutation %s %s", r.Method, path)
			w.WriteHeader(400)
		}
	}))
	check := resource.ComposeAggregateTestCheckFunc(
		checkBoundIDs(boundIDs),
		resource.TestCheckNoResourceAttr("laravelforge_org_storage_provider.item", "secret_key_wo"),
		resource.TestCheckNoResourceAttr("laravelforge_org_storage_provider.item", "access_key_wo"),
		resource.TestCheckResourceAttr("laravelforge_org_storage_provider.item", "credentials_wo_version", "1"),
	)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: config, Check: check},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: config, Check: resource.ComposeAggregateTestCheckFunc(check, resource.TestCheckResourceAttr("laravelforge_site_heartbeat.item", "status", "beating"))},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	for path, rec := range remote {
		if posts[path] != 1 || deletes[path+"/"+rec.id] != 1 {
			t.Errorf("%s must be created and explicitly destroyed once", rec.name)
		}
	}
}
