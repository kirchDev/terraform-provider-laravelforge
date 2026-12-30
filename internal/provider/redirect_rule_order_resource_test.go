package provider

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestAccRedirectRuleOrder(t *testing.T) {
	const endpoint = testForgeSitePath + "/redirect-rules"
	var mu sync.Mutex
	order := []int{12, 34}
	writes := 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + endpoint:
			_, _ = fmt.Fprint(w, redirectRuleRows(12, 34))
		case "GET " + endpoint + "/export":
			redirectRuleCSV(t, w, req, order)
		case "PUT " + endpoint + "/reorder":
			writes++
			order[0], order[1] = order[1], order[0]
			requireSiteBody(t, req, fmt.Sprintf(`{"redirects":[%d,%d]}`, order[0], order[1]))
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected redirect request %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_redirect_rule_order.test"
	const initial = `
resource "laravelforge_redirect_rule_order" "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  redirects = [34, 12]
}
`
	updated := strings.Replace(initial, "34, 12", "12, 34", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: initial, Check: resource.TestCheckResourceAttr(rn, "redirects.0", "34")},
			{Config: updated, Check: resource.TestCheckResourceAttr(rn, "redirects.0", "12"), ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}},
			{ResourceName: rn, ImportState: true, ImportStateId: "test/11/22", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "site_id"},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != 2 {
		t.Errorf("expected 2 order writes, got %d", writes)
	}
}
