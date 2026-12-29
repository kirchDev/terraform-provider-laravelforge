package provider

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

func TestAccSSLCertificateMigration(t *testing.T) {
	var mu sync.Mutex
	var creates, actions, deletes int
	var active, exists bool
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		item := testCertificatePath + "/" + strconv.Itoa(creates)
		switch req.Method + " " + req.URL.Path {
		case "POST " + testCertificatePath:
			creates++
			if exists || creates > 2 {
				t.Error("certificate was unexpectedly reissued")
			}
			active = creates == 2
			expectedKey := "mock-key"
			if active {
				expectedKey = "rotated"
			}
			requireSiteBody(t, req, fmt.Sprintf(`{"type":"existing","enable":%t,"existing":{"key":%q,"certificate":"mock-chain"}}`, active, expectedKey))
			exists = true
			writeJSONAPI(w, 202, strconv.Itoa(creates), "certificates", map[string]any{"type": "existing"})
		case "GET " + item:
			if !exists {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, strconv.Itoa(creates), "certificates", map[string]any{"type": "existing", "status": "installed", "active": active})
		case "POST " + item + "/actions":
			actions++
			requireSiteBody(t, req, `{"action":"enable"}`)
			active = true
			w.WriteHeader(202)
		case "DELETE " + item:
			deletes++
			exists = false
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected certificate request %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_ssl_certificate.test"
	cfg := func(material string, enable bool) string {
		return fmt.Sprintf(`
resource "laravelforge_ssl_certificate" "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  domain_id = 33
  type = "existing"
  enable = %t
  %s
}
`, enable, material)
	}
	const legacy = "key = \"mock-key\"\n  certificate = \"mock-chain\""
	const nested = `existing_certificate = { key = "mock-key", certificate = "mock-chain" }`
	const writeOnly = `existing_certificate_wo = { key = "mock-key", certificate = "mock-chain" }
  existing_certificate_wo_version = 1`
	const rotated = `existing_certificate_wo = { key = "rotated", certificate = "mock-chain" }
  existing_certificate_wo_version = 2`
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: cfg(legacy, false), Check: resource.TestCheckResourceAttr(rn, "id", "1")},
			{Config: cfg(nested, false), ConfigPlanChecks: inPlace, Check: resource.TestCheckResourceAttr(rn, "id", "1")},
			{Config: cfg(writeOnly, false), ConfigPlanChecks: inPlace, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(rn, "existing_certificate_wo.key"),
				resource.TestCheckNoResourceAttr(rn, "existing_certificate_wo.certificate"),
				resource.TestCheckNoResourceAttr(rn, "existing_certificate.key"),
				resource.TestCheckNoResourceAttr(rn, "key"),
				resource.TestCheckResourceAttr(rn, "id", "1"),
			)},
			{Config: cfg(writeOnly, true), ConfigPlanChecks: inPlace, Check: resource.TestCheckResourceAttr(rn, "active", "true")},
			{Config: cfg(rotated, true), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionDestroyBeforeCreate)}}, Check: resource.TestCheckResourceAttr(rn, "id", "2")},
			{ResourceName: rn, ImportState: true, ImportStateId: "test/11/22/33/2", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"enable", "existing_certificate_wo_version"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if creates != 2 || actions != 1 || deletes != 2 {
		t.Errorf("got %d creates, %d activation actions and %d deletes", creates, actions, deletes)
	}
}

// Forge reports the certificate's underlying type after cloning and never
// returns its source ID. Importing the clone must not destroy it.
func TestAccSSLCertificateImportedClone(t *testing.T) {
	const rn = "laravelforge_ssl_certificate.test"
	const config = `
resource "laravelforge_ssl_certificate" "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  domain_id = 33
  type = "clone"
  clone = { certificate_id = 123 }
}
`
	const adoption = `
import {
  to = laravelforge_ssl_certificate.test
  id = "test/11/22/33/44/clone/123"
}
`
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + testCertificatePath + "/44":
			writeJSONAPI(w, 200, "44", "certificates", map[string]any{"type": "existing", "active": true, "status": "installed"})
		case "DELETE " + testCertificatePath + "/44":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request during clone import %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		Steps: []resource.TestStep{
			{Config: config + adoption, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "44"),
				resource.TestCheckResourceAttr(rn, "type", "clone"),
				resource.TestCheckResourceAttr(rn, "certificate_type", "existing"),
				resource.TestCheckResourceAttr(rn, "clone.certificate_id", "123"),
			)},
			{Config: config, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
}
func TestAccSSLCertificateImportDecision(t *testing.T) {
	const rn = "laravelforge_ssl_certificate.test"
	const base = `
resource "laravelforge_ssl_certificate" "test" {
 organization = "test"
 server_id = 11
 site_id = 22
 domain_id = 33
`
	const existing = base + ` type="existing"
}
`
	const clone = base + ` type="clone"
 clone={ certificate_id = 123 }
`
	const decision = ` clone_transition={ action = "adopt", certificate_id = 44 }
}
`
	var mu sync.Mutex
	var created, deleted int
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + testCertificatePath + "/44":
			writeJSONAPI(w, 200, "44", "certificates", map[string]any{"type": "existing", "status": "failed", "active": false})
		case "POST " + testCertificatePath:
			created++
			if deleted != 1 {
				t.Error("clone issued before explicit replacement")
			}
			requireSiteBody(t, req, `{"type":"clone","clone":{"certificate_id":777}}`)
			writeJSONAPI(w, 202, "45", "certificates", map[string]any{"type": "existing"})
		case "GET " + testCertificatePath + "/45":
			writeJSONAPI(w, 200, "45", "certificates", map[string]any{"type": "existing", "status": "installed", "active": true})
		case "DELETE " + testCertificatePath + "/44", "DELETE " + testCertificatePath + "/45":
			deleted++
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request during adoption %s %s", req.Method, req.URL)
			w.WriteHeader(422)
		}
	}))
	replaced := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionDestroyBeforeCreate)}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		Steps: []resource.TestStep{
			{Config: existing, ResourceName: rn, ImportState: true, ImportStateId: "test/11/22/33/44", ImportStatePersist: true},
			{Config: existing, PlanOnly: true},
			{Config: existing, PlanOnly: true},
			{Config: clone + "}", ExpectError: regexp.MustCompile("Unknown certificate origin")},
			{Config: clone + strings.Replace(decision, "adopt", "replace", 1), PlanOnly: true, ExpectNonEmptyPlan: true},
			{Config: clone + decision, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "id", "44"), resource.TestCheckResourceAttr(rn, "clone.certificate_id", "123"),
			)},
			{Config: clone + decision, PlanOnly: true},
			{Config: clone + "}", Check: resource.TestCheckResourceAttr(rn, "id", "44")},
			{Config: strings.Replace(clone, "123", "777", 1) + "}", ConfigPlanChecks: replaced, Check: resource.TestCheckResourceAttr(rn, "id", "45")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if created != 1 || deleted != 2 {
		t.Fatalf("expected one replacement and cleanup, got %d POSTs and %d DELETEs", created, deleted)
	}
}

func TestAccSSLCertificateTaintGuard(t *testing.T) {
	const rn = "laravelforge_ssl_certificate.test"
	const config = `
resource "laravelforge_ssl_certificate" "test" {
 organization = "test"
 server_id=11
 site_id=22
 domain_id=33
 type="existing"
}
`
	const imported = `
import {
 to=laravelforge_ssl_certificate.test
 id="test/11/22/33/44"
}
`
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + testCertificatePath + "/44":
			writeJSONAPI(w, 200, "44", "certificates", map[string]any{"type": "existing", "status": "installed", "active": true})
		case "DELETE " + testCertificatePath + "/44":
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected certificate write during taint test %s %s", req.Method, req.URL)
			w.WriteHeader(422)
		}
	}))
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_5_0)},
		Steps: []resource.TestStep{
			{Config: config + imported, Check: resource.TestCheckResourceAttr(rn, "id", "44")},
			{Config: config, Taint: []string{rn}, ExpectError: regexp.MustCompile("provide both the private key and the certificate chain")},
		},
	})
}
