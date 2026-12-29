package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/knownvalue"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfjsonpath"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

const testLoadBalancingPath = testForgeSitePath + "/load-balancing-nodes"

func TestSiteLoadBalancingLifecycle(t *testing.T) {
	const node1 = `{"id":"a","attributes":{"server_id":"3","weight":2,"port":8080,"backup":false,"down":false}}`
	const node2 = `{"id":"b","attributes":{"server_id":4,"weight":1,"port":80,"backup":true,"down":false}}`
	const original = `{"data":[` + node1 + `,` + node2 + `]}`
	const updated = `{"data":[{"id":"a","attributes":{"server_id":3,"weight":7,"port":8080,"backup":false,"down":true}},` + node2 + `]}`
	const preserved = `[{"server_id":3,"weight":2,"port":8080,"backup":false,"down":false},{"server_id":4,"weight":1,"port":80,"backup":true,"down":false}]`
	const changed = `[{"server_id":4,"weight":1,"backup":true},{"server_id":3,"weight":7,"port":8080,"down":true}]`
	c := serverMockClient(t,
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, original},
		serverAPIStep{"PUT " + testLoadBalancingPath, `{"balancer_method":"round_robin","balancing":` + preserved + `}`, 202, ""},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, original},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, original},
		serverAPIStep{"PUT " + testLoadBalancingPath, `{"balancer_method":"least_conn","balancer_keepalive_max_connections":0,"balancing":` + changed + `}`, 202, ""},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, updated},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, original},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, updated},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, updated},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 404, ""},
	)
	r := &siteLoadBalancingResource{client: c}
	created := serverCreate(t, r, testSiteFields+`"balancer_method":"round_robin"}`)
	checkServerDiags(t, created.Diagnostics)
	var m siteLoadBalancingResourceModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if m.NodeCount.ValueInt64() != 2 || !m.BalancerKeepaliveMaxConnections.IsNull() {
		t.Fatal("omitted node configuration not preserved")
	}
	update := serverUpdate(t, r, created.State, testSiteFields+`"balancer_method":"least_conn","balancer_keepalive_max_connections":0,"balancing":`+changed+`}`)
	checkServerDiags(t, update.Diagnostics)
	checkServerDiags(t, update.State.Get(t.Context(), &m))
	var nodes []siteLoadBalancingNode
	checkServerDiags(t, m.Balancing.ElementsAs(t.Context(), &nodes, false))
	if len(nodes) != 2 || nodes[0].ID.ValueString() != "b" || !nodes[0].Backup.ValueBool() || !nodes[1].Down.ValueBool() || nodes[1].Weight.ValueInt64() != 7 {
		t.Fatal("balancer settings were not mapped in configuration order")
	}
	refresh := resource.ReadResponse{State: update.State}
	r.Read(t.Context(), resource.ReadRequest{State: update.State}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	checkServerDiags(t, refresh.State.Get(t.Context(), &m))
	checkServerDiags(t, m.Balancing.ElementsAs(t.Context(), &nodes, false))
	if nodes[1].Down.ValueBool() || nodes[1].Weight.ValueInt64() != 2 || m.BalancerMethod.ValueString() != "least_conn" {
		t.Fatal("node drift lost or unreadable method changed")
	}
	imported := serverImport(t, r, "test/11/22")
	checkServerDiags(t, imported.Get(t.Context(), &m))
	if !m.BalancerMethod.IsNull() || !m.BalancerKeepaliveMaxConnections.IsNull() {
		t.Fatal("import invented unreadable settings")
	}
	var observed siteLoadBalancingDataSourceModel
	checkServerDiags(t, serverDataRead(t, &siteLoadBalancingDataSource{client: c}, `{"organization":"test","server_id":11,"site_id":22}`).Get(t.Context(), &observed))
	if !observed.Balancing.Equal(m.Balancing) || observed.NodeCount.ValueInt64() != 2 {
		t.Fatal("node data source inconsistent")
	}
	gone := resource.ReadResponse{State: imported}
	r.Read(t.Context(), resource.ReadRequest{State: imported}, &gone)
	checkServerDiags(t, gone.Diagnostics)
	if !gone.State.Raw.IsNull() {
		t.Error("removed site retained")
	}
	r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &resource.DeleteResponse{})
}

func TestSiteLoadBalancingPutConfirmation(t *testing.T) {
	const get = "GET " + testLoadBalancingPath
	const put = "PUT " + testLoadBalancingPath
	const body = `{"balancer_method":"round_robin","balancing":[{"server_id":3,"weight":2,"port":80,"backup":false,"down":false}]}`
	current := serverAPIStep{get, "", 200, `{"data":[{"id":"7","attributes":{"server_id":3,"weight":2,"port":80,"backup":false,"down":false}}]}`}
	failedRead := serverAPIStep{get, "", 503, `{"message":"private-detail"}`}
	accepted := serverAPIStep{put, body, 202, ""}

	for _, tc := range []struct {
		name     string
		steps    []serverAPIStep
		method   string
		accepted bool
	}{
		{"initial GET", []serverAPIStep{failedRead}, http.MethodGet, false},
		{"rejected PUT", []serverAPIStep{current, {put, body, 403, `{"message":"private-detail"}`}}, http.MethodPut, false},
		{"malformed PUT response", []serverAPIStep{current, {put, body, 202, "private-detail"}}, "", false},
		{"confirmation GET", []serverAPIStep{current, accepted, failedRead}, http.MethodGet, true},
		{"malformed confirmation", []serverAPIStep{current, accepted, {get, "", 200, "private-detail"}}, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &siteLoadBalancingResource{client: serverMockClient(t, tc.steps...)}
			var m siteLoadBalancingResourceModel
			cfg := serverConfig(t, r, testSiteFields+`"balancer_method":"round_robin"}`)
			checkServerDiags(t, cfg.Get(t.Context(), &m))
			err := r.put(t.Context(), &m)
			if err == nil || strings.Contains(err.Error(), "private-detail") {
				t.Fatal("expected a safe error")
			}
			if tc.method != "" && !client.RequestFailed(err, tc.method) {
				t.Errorf("lost %s cause in %v", tc.method, err)
			}
			for _, hint := range []string{"Forge accepted", "may already be in effect", "fresh plan with refresh enabled", "review the nodes"} {
				if strings.Contains(err.Error(), hint) != tc.accepted {
					t.Fatalf("unexpected guidance in %v", err)
				}
			}
		})
	}
}

func TestSiteLoadBalancingCancelledConfirmation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var puts, confirmations atomic.Int32
	r := &siteLoadBalancingResource{client: siteAPIClient(t, func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "PUT " + testLoadBalancingPath:
			puts.Add(1)
			w.WriteHeader(http.StatusAccepted)
		case "GET " + testLoadBalancingPath:
			if puts.Load() == 0 {
				_, _ = fmt.Fprint(w, `{"data":[{"id":"7","attributes":{"server_id":3,"weight":2,"port":80,"backup":false,"down":false}}]}`)
				return
			}
			confirmations.Add(1)
			cancel()
			<-req.Context().Done()
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	})}
	var m siteLoadBalancingResourceModel
	cfg := serverConfig(t, r, testSiteFields+`"balancer_method":"round_robin"}`)
	checkServerDiags(t, cfg.Get(ctx, &m))
	err := r.put(ctx, &m)
	if !errors.Is(err, context.Canceled) || !client.RequestFailed(err, http.MethodGet) || !strings.Contains(err.Error(), "Forge accepted") {
		t.Fatalf("expected cancellation during confirmation of an accepted PUT, got %v", err)
	}
	if puts.Load() != 1 || confirmations.Load() != 1 {
		t.Fatalf("got %d PUTs and %d confirmation reads", puts.Load(), confirmations.Load())
	}
}

func TestSiteLoadBalancingValidation(t *testing.T) {
	r := &siteLoadBalancingResource{client: serverMockClient(t,
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, `{"data":[]}`},
		serverAPIStep{"GET " + testLoadBalancingPath, "", 200, `{"data":[{"id":"x","attributes":{"server_id":"broken","weight":1}}]}`},
	)}
	for _, invalid := range []string{
		`"balancer_method":"unknown"`,
		`"balancer_keepalive_max_connections":257`,
		`"balancer_keepalive_max_connections":-1`,
		`"balancing":[]`,
		`"balancing":[null]`,
		`"balancing":[{"server_id":0,"weight":1}]`,
		`"balancing":[{"server_id":5,"weight":0}]`,
		`"balancing":[{"server_id":5,"weight":1,"port":65536}]`,
		`"balancing":[{"server_id":5,"weight":1,"port":0}]`,
	} {
		var out resource.ValidateConfigResponse
		request := testSiteFields + `"balancer_method":"ip_hash",` + invalid + "}"
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, request)}, &out)
		if !out.Diagnostics.HasError() {
			t.Errorf("configuration accepted %s", invalid)
		}
	}
	for range 2 {
		resp := serverCreate(t, r, testSiteFields+`"balancer_method":"ip_hash"}`)
		if !resp.Diagnostics.HasError() {
			t.Fatal("invalid configuration should fail before PUT")
		}
	}
}

func balancingReplacementStep(rn, config, field string, want knownvalue.Check) acctest.TestStep {
	return acctest.TestStep{
		Config:             config,
		PlanOnly:           true,
		ExpectNonEmptyPlan: true,
		ConfigPlanChecks: acctest.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
			plancheck.ExpectResourceAction(rn, plancheck.ResourceActionDestroyBeforeCreate),
			plancheck.ExpectKnownValue(rn, tfjsonpath.New(field), want),
		}},
	}
}

func TestAccSiteLoadBalancing(t *testing.T) {
	var mu sync.Mutex
	weight := 2
	puts := 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + testLoadBalancingPath:
			_, _ = fmt.Fprintf(w, `{"data":[{"id":"a","attributes":{"server_id":3,"weight":%d,"port":80,"backup":false,"down":false}}]}`, weight)
		case "PUT " + testLoadBalancingPath:
			puts++
			if puts == 3 {
				weight = 3
			}
			body := decodeBody(req)
			nodes, ok := body["balancing"].([]any)
			if keepalive, set := body["balancer_keepalive_max_connections"]; (puts == 1 && set) || (puts > 1 && keepalive != float64(5)) {
				t.Errorf("unexpected keepalive in PUT %d: %v", puts, body)
			}
			if !ok || len(nodes) != 1 || nodes[0].(map[string]any)["weight"] != float64(weight) {
				t.Errorf("unexpected balancing request %v", body)
			}
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected balancer request %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_site_load_balancing.test"
	const methodOnly = `
resource "laravelforge_site_load_balancing" "test" {
  organization = "test"
  server_id = 11
  site_id = 22
  balancer_method = "ip_hash"
}
`
	initial := strings.Replace(methodOnly, "\n}", "\n  balancer_keepalive_max_connections = 5\n}", 1)
	managed := strings.Replace(initial, "\n}", "\n  balancing = [{ server_id = 3, weight = 2 }]\n}", 1)
	updated := strings.Replace(managed, "weight = 2", "weight = 3", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{
				Config: methodOnly,
				ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectUnknownValue(rn, tfjsonpath.New("balancer_keepalive_max_connections")),
				}},
				Check: acctest.ComposeAggregateTestCheckFunc(
					acctest.TestCheckNoResourceAttr(rn, "balancer_keepalive_max_connections"),
					acctest.TestCheckResourceAttr(rn, "balancing.0.id", "a"),
				),
			},
			{Config: methodOnly, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{
				Config: initial,
				ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(rn, tfjsonpath.New("balancer_keepalive_max_connections"), knownvalue.Int64Exact(5)),
				}},
				Check: acctest.ComposeAggregateTestCheckFunc(
					acctest.TestCheckResourceAttr(rn, "balancing.0.id", "a"),
					acctest.TestCheckResourceAttr(rn, "balancing.0.port", "80"),
					acctest.TestCheckResourceAttr(rn, "node_count", "1"),
					acctest.TestCheckResourceAttr(rn, "balancer_keepalive_max_connections", "5"),
				),
			},
			{Config: initial, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			// Node reads omit keepalive. Removing the argument alone must preserve the saved value without a PUT.
			{
				Config:           methodOnly,
				ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}},
				Check:            acctest.TestCheckResourceAttr(rn, "balancer_keepalive_max_connections", "5"),
			},
			{Config: strings.Replace(initial, "ip_hash", "round_robin", 1), PlanOnly: true, ExpectNonEmptyPlan: true, ConfigPlanChecks: acctest.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
				plancheck.ExpectUnknownValue(rn, tfjsonpath.New("balancing")),
			}}},
			{
				Config:             strings.Replace(initial, "balancer_keepalive_max_connections = 5", "balancer_keepalive_max_connections = 9", 1),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
				ConfigPlanChecks: acctest.ConfigPlanChecks{PostApplyPostRefresh: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate),
					plancheck.ExpectKnownValue(rn, tfjsonpath.New("balancer_keepalive_max_connections"), knownvalue.Int64Exact(9)),
					plancheck.ExpectUnknownValue(rn, tfjsonpath.New("balancing")),
				}},
			},
			balancingReplacementStep(rn, strings.Replace(initial, "server_id = 11", "server_id = 12", 1), "server_id", knownvalue.Int64Exact(12)),
			balancingReplacementStep(rn, strings.Replace(initial, "site_id = 22", "site_id = 23", 1), "site_id", knownvalue.Int64Exact(23)),
			balancingReplacementStep(rn, strings.Replace(initial, `organization = "test"`, `organization = "other"`, 1), "organization", knownvalue.StringExact("other")),
			{Config: managed, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
			{Config: updated, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}},
			{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
			{ResourceName: rn, ImportState: true, ImportStateId: "test/11/22", ImportStateVerify: true, ImportStateVerifyIdentifierAttribute: "site_id", ImportStateVerifyIgnore: []string{"balancer_method", "balancer_keepalive_max_connections"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if puts != 3 {
		t.Fatalf("expected 3 writes, got %d", puts)
	}
}
