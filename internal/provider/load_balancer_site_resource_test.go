package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"
)

func TestAccLoadBalancerSite(t *testing.T) {
	var mu sync.Mutex
	deleted := false
	creates, updates := 0, 0
	weight := 1
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/orgs/test/servers/3/sites/balancer":
			creates++
			body := decodeBody(r)
			if !reflect.DeepEqual(body, map[string]any{"domain": "example.test", "balancing": []any{map[string]any{"server_id": float64(4), "weight": float64(1)}}}) {
				t.Errorf("unexpected create: %#v", body)
			}
			writeJSONAPI(w, 202, "9", "sites", map[string]any{"status": "installing"})
		case "GET /api/orgs/test/sites/9":
			if deleted {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, "9", "sites", map[string]any{"name": "example.test", "url": "https://example.test", "status": "installed", "wildcards": false})
		case "GET /api/orgs/test/servers/3/sites":
			_, _ = fmt.Fprint(w, `{"data":[{"id":"9","type":"sites"}]}`)
		case "GET /api/orgs/test/servers/3/sites/9/load-balancing-nodes":
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"7","attributes":{"server_id":"4","weight":%d,"port":80,"backup":false,"down":false}}]}`, weight)
		case "PUT /api/orgs/test/servers/3/sites/9/load-balancing-nodes":
			updates++
			var body struct {
				Method    string           `json:"balancer_method"`
				Keepalive int              `json:"balancer_keepalive_max_connections"`
				Nodes     []map[string]any `json:"balancing"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Method != "least_conn" || body.Keepalive != 5 ||
				len(body.Nodes) != 1 || body.Nodes[0]["server_id"] != float64(4) || body.Nodes[0]["weight"] != float64(2) || body.Nodes[0]["id"] != nil {
				t.Errorf("unexpected PUT: %#v %v", body, err)
			}
			weight = 2
			w.WriteHeader(202)
		case "DELETE /api/orgs/test/servers/3/sites/9":
			deleted = true
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(404)
		}
	}))
	const rn = "laravelforge_load_balancer_site.test"
	const site = `
resource "laravelforge_load_balancer_site" "test" {
  organization = "test"
  server_id = 3
  domain = "example.test"
}
`
	cfg := strings.Replace(site, "\n}", "\n  balancing = [{ server_id = 4, weight = 1 }]\n}", 1)
	changed := strings.Replace(cfg, "weight = 1", "weight = 2", 1)
	const withSettings = "  balancer_method = \"least_conn\"\n  balancer_keepalive_max_connections = 5\n  domain ="
	updated := strings.Replace(changed, "  domain =", withSettings, 1)
	settingsOnly := strings.Replace(site, "  domain =", withSettings, 1)
	methodOnly := strings.Replace(site, "\n}", "\n  balancer_method = \"least_conn\"\n}", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(rn, "id", "9"), resource.TestCheckResourceAttr(rn, "balancing.0.port", "80"), resource.TestCheckResourceAttr(rn, "node_count", "1"))},
			{Config: cfg, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: site, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: changed, PlanOnly: true, ExpectError: regexp.MustCompile("Balancing method required")},
			{Config: updated, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}, Check: resource.TestCheckResourceAttr(rn, "balancing.0.weight", "2")},
			{Config: settingsOnly, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(rn, "balancing.0.id", "7"),
				resource.TestCheckResourceAttr(rn, "balancer_keepalive_max_connections", "5"),
				resource.TestCheckResourceAttr(rn, "allow_wildcard_subdomains", "false"),
			)},
			// Node reads omit keepalive. Removing the argument alone must preserve the saved value without a PUT.
			{
				Config:           methodOnly,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            resource.TestCheckResourceAttr(rn, "balancer_keepalive_max_connections", "5"),
			},
			{Config: strings.Replace(settingsOnly, "least_conn", "round_robin", 1), PlanOnly: true, ExpectNonEmptyPlan: true, ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
				plancheck.ExpectUnknownValue(rn, tfjsonpath.New("balancing")),
			}}},
			{
				Config:             strings.Replace(settingsOnly, "balancer_keepalive_max_connections = 5", "balancer_keepalive_max_connections = 9", 1),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: resource.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(rn, tfjsonpath.New("balancer_keepalive_max_connections"), knownvalue.Int64Exact(9)),
					plancheck.ExpectUnknownValue(rn, tfjsonpath.New("balancing")),
				}},
			},
			balancingReplacementStep(rn, strings.Replace(settingsOnly, "\n}", "\n  allow_wildcard_subdomains = true\n}", 1), "allow_wildcard_subdomains", knownvalue.Bool(true)),
			balancingReplacementStep(rn, strings.Replace(settingsOnly, `domain = "example.test"`, `domain = "other.test"`, 1), "domain", knownvalue.StringExact("other.test")),
			balancingReplacementStep(rn, strings.Replace(settingsOnly, "server_id = 3", "server_id = 4", 1), "server_id", knownvalue.Int64Exact(4)),
			balancingReplacementStep(rn, strings.Replace(settingsOnly, `organization = "test"`, `organization = "other"`, 1), "organization", knownvalue.StringExact("other")),
			{ResourceName: rn, ImportState: true, ImportStateId: "test/3/9", ImportStateVerify: true, ImportStateVerifyIgnore: []string{"balancer_method", "balancer_keepalive_max_connections"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if !deleted || creates != 1 || updates != 1 {
		t.Errorf("creates=%d updates=%d deleted=%t", creates, updates, deleted)
	}
}
