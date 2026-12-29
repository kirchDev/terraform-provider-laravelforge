package provider

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
)

func TestBalancingSavedPlan(t *testing.T) {
	const get = "GET " + testLoadBalancingPath
	const put = "PUT " + testLoadBalancingPath
	const a = `"server_id":3,"weight":2,"port":80,"backup":false,"down":false`
	const b = `"server_id":4,"weight":1,"port":443,"backup":true,"down":false`
	const rowA = `{"id":"a","attributes":{` + a + `}}`
	const rowB = `{"id":"b","attributes":{` + b + `}}`
	const single = `[{"id":"a",` + a + `}]`
	const both = `[{"id":"a",` + a + `},{"id":"b",` + b + `}]`
	const down = `"server_id":3,"weight":2,"port":80,"backup":false,"down":true`
	const current = `{"data":[` + rowB + `,` + rowA + `]}`
	const config = `"balancer_method":"ip_hash","balancer_keepalive_max_connections":99,"balancing":[{` + a + `}]}`
	const settings = `"balancer_method":"least_conn","balancer_keepalive_max_connections":0,"balancing":`
	const prior = `"balancer_method":"round_robin","balancer_keepalive_max_connections":5,"balancing":`
	for _, owner := range []struct {
		name, prefix, ignored string
		resource              resource.Resource
	}{
		{"singleton", testSiteFields, `{"organization":"other","server_id":33,"site_id":44,`, NewSiteLoadBalancingResource()},
		{"site", `{"organization":"test","server_id":11,"id":22,"domain":"site.test",`,
			`{"organization":"other","server_id":33,"domain":"other.test",`, NewLoadBalancerSiteResource()},
	} {
		t.Run(owner.name, func(t *testing.T) {
			for _, tc := range []struct {
				name, before, plan, raw, get, body, read string
			}{
				// Apply.Config contains one node. Core retained the two refreshed nodes in the plan.
				{"ignored list", both, both, config, current, `[{` + a + `},{` + b + `}]`, current},
				{"ignored weight", single, `[{"id":null,` + down + `}]`, strings.Replace(strings.Replace(config, `"weight":2`, `"weight":9`, 1), `"down":false`, `"down":true`, 1),
					`{"data":[` + rowA + `]}`, `[{` + down + `}]`, `{"data":[{"id":"a","attributes":{` + down + `}}]}`},
				{"intentional removal", both, single, config, current, `[{` + a + `}]`, `{"data":[` + rowA + `]}`},
				{"changed after plan", single, single, config, current, "", ""},
				{"conflicting removal", both, single, config, strings.Replace(current, `"weight":1`, `"weight":8`, 1), "", ""},
				{"replaced ID", both, single, config, strings.Replace(current, `"id":"a"`, `"id":"c"`, 1), "", ""},
				{"omitted but ignored", single, single, `"balancer_method":"least_conn","balancer_keepalive_max_connections":0}`, current, "", ""},
			} {
				t.Run(tc.name, func(t *testing.T) {
					steps := []serverAPIStep{{get, "", 200, tc.get}}
					if tc.body != "" {
						steps = append(steps, serverAPIStep{put, `{` + settings + tc.body + `}`, 202, ""}, serverAPIStep{get, "", 200, tc.read})
					}
					r := owner.resource
					client := serverMockClient(t, steps...)
					var configured resource.ConfigureResponse
					r.(resource.ResourceWithConfigure).Configure(t.Context(), resource.ConfigureRequest{ProviderData: client}, &configured)
					checkServerDiags(t, configured.Diagnostics)
					state := tfsdk.State(serverPlan(t, r, owner.prefix+prior+tc.before+`}`))
					// Apply.Config can also contain ignored changes to the site identity.
					// Reads, writes and state must stay on the planned site test/11/22.
					resp := serverUpdate(t, r, state, owner.prefix+settings+tc.plan+`}`, owner.ignored+tc.raw)
					if tc.body == "" {
						if !resp.Diagnostics.HasError() {
							t.Fatal("stale plan must stop before writing")
						}
						var count int64
						var method string
						checkServerDiags(t, resp.State.GetAttribute(t.Context(), path.Root("node_count"), &count))
						checkServerDiags(t, resp.State.GetAttribute(t.Context(), path.Root("balancer_method"), &method))
						if count != 2 || method != "round_robin" {
							t.Fatal("expected current nodes with the prior method")
						}
						detail := resp.Diagnostics.Errors()[0].Detail()
						if !strings.Contains(detail, "fresh plan with refresh enabled") || strings.Contains(detail, "Forge accepted") {
							t.Fatalf("unexpected conflict diagnostic: %s", detail)
						}
						return
					}
					checkServerDiags(t, resp.Diagnostics)
					var got siteLoadBalancingResourceModel
					if owner.name == "site" {
						var site loadBalancerSiteModel
						checkServerDiags(t, resp.State.Get(t.Context(), &site))
						if site.Domain.ValueString() != "site.test" {
							t.Fatal("ignored domain changed the site binding")
						}
						got = site.settings()
					} else {
						checkServerDiags(t, resp.State.Get(t.Context(), &got))
					}
					var nodes []siteLoadBalancingNode
					checkServerDiags(t, got.Balancing.ElementsAs(t.Context(), &nodes, false))
					if got.Organization.ValueString() != "test" || got.ServerID.ValueInt64() != 11 ||
						got.BalancerMethod.ValueString() != "least_conn" || got.BalancerKeepaliveMaxConnections.IsNull() || got.BalancerKeepaliveMaxConnections.ValueInt64() != 0 ||
						got.SiteID.ValueInt64() != 22 || len(nodes) != strings.Count(tc.plan, `"id"`) || int64(len(nodes)) != got.NodeCount.ValueInt64() || nodes[0].ID.ValueString() != "a" {
						t.Fatal("state must retain the planned settings and confirmed nodes in plan order")
					}
				})
			}
		})
	}
}

func TestBalancingPreflight(t *testing.T) {
	const row = `{"id":"a","attributes":{"server_id":"3","weight":2,"port":80,"backup":false,"down":false}}`
	for name, response := range map[string]string{
		"missing flag":       strings.Replace(row, `,"down":false`, "", 1),
		"missing port":       strings.Replace(row, `,"port":80`, "", 1),
		"null backup":        strings.Replace(row, `"backup":false`, `"backup":null`, 1),
		"missing ID":         strings.Replace(row, `"id":"a",`, "", 1),
		"foreign type":       strings.Replace(row, `"id":"a"`, `"id":"a","type":"sites"`, 1),
		"duplicate ID":       row + "," + strings.Replace(row, `"server_id":"3"`, `"server_id":"4"`, 1),
		"duplicate endpoint": row + "," + strings.Replace(row, `"id":"a"`, `"id":"b"`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := &siteLoadBalancingResource{client: serverMockClient(t, serverAPIStep{"GET " + testLoadBalancingPath, "", 200, `{"data":[` + response + `]}`})}
			state := tfsdk.State(serverPlan(t, r, testSiteFields+`"balancer_method":"round_robin"}`))
			resp := serverUpdate(t, r, state, testSiteFields+`"balancer_method":"least_conn"}`)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "Forge accepted") {
				t.Fatal("unsafe node list allowed")
			}
		})
	}
}

func TestBalancingUpdateScope(t *testing.T) {
	const node = `{"id":"a","server_id":3,"weight":2,"port":80,"backup":false,"down":false}`
	const base = testSiteFields + `"balancer_method":"round_robin","balancing":[` + node + `]}`
	for name, input := range map[string]string{
		"organization":   strings.Replace(base, `"test"`, `"other"`, 1),
		"server":         strings.Replace(base, `"server_id":11`, `"server_id":33`, 1),
		"site":           strings.Replace(base, `"site_id":22`, `"site_id":44`, 1),
		"node ID":        strings.Replace(base, `"id":"a"`, `"id":"foreign"`, 1),
		"empty method":   strings.Replace(base, `"round_robin"`, `""`, 1),
		"missing method": strings.Replace(base, `"round_robin"`, `null`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			r := &siteLoadBalancingResource{client: serverMockClient(t)}
			state := tfsdk.State(serverPlan(t, r, base))
			resp := serverUpdate(t, r, state, input, base)
			if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(state.Raw) {
				t.Fatal("cannot apply unverified settings to another site or node")
			}
		})
	}
}

func TestBalancingIgnoredIndex(t *testing.T) {
	// Both nodes use the same server. An ignored flag at index zero must
	// not move to a new endpoint just because its port is unspecified.
	const prefix = testSiteFields + `"balancer_method":"round_robin","balancing":[`
	const before = prefix + `{"id":"a","server_id":3,"weight":2,"port":80,"down":true,"backup":false},` +
		`{"id":"b","server_id":3,"weight":4,"port":443,"down":false,"backup":true}]}`
	const raw = prefix + `{"server_id":3,"weight":4,"down":false},{"server_id":3,"weight":2,"port":80}]}`
	plan := strings.Replace(raw, `"down":false`, `"down":true`, 1)
	r := &siteLoadBalancingResource{client: serverMockClient(t)}
	state := tfsdk.State(serverPlan(t, r, before))
	resp := serverUpdate(t, r, state, plan, raw)
	if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "ignore_changes") || !resp.State.Raw.Equal(state.Raw) {
		t.Fatal("expected an ambiguous ignored field to stop the update")
	}
}

// The CLI has already saved the plan when this check runs.
type addBalancingNode struct{ present *atomic.Bool }

func (c addBalancingNode) CheckPlan(context.Context, plancheck.CheckPlanRequest, *plancheck.CheckPlanResponse) {
	c.present.Store(true)
}

func TestAccBalancingSavedPlan(t *testing.T) {
	const first = `{"id":"a","attributes":{"server_id":3,"weight":2,"port":80,"backup":false,"down":false}}`
	const second = `{"id":"b","attributes":{"server_id":4,"weight":1,"port":443,"backup":true,"down":false}}`
	var extra atomic.Bool
	var writes atomic.Int32
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.Method + " " + req.URL.Path {
		case "GET " + testLoadBalancingPath:
			rows := first
			if extra.Load() {
				rows += "," + second
			}
			_, _ = fmt.Fprintf(w, `{"data":[%s]}`, rows)
		case "PUT " + testLoadBalancingPath:
			n := writes.Add(1)
			body := decodeBody(req)
			nodes, ok := body["balancing"].([]any)
			if !ok || len(nodes) != int(n) || n > 2 || (n == 1 && body["balancer_method"] != "round_robin") ||
				(n == 2 && (body["balancer_method"] != "least_conn" || nodes[1].(map[string]any)["server_id"] != float64(4))) {
				t.Errorf("unexpected PUT %d: %v", n, body)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected request %s %s", req.Method, req.URL)
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	const address = "laravelforge_site_load_balancing.existing"
	const initial = `
resource "laravelforge_site_load_balancing" "existing" {
  organization = "test"
  server_id = 11
  site_id = 22
  balancer_method = "round_robin"
  balancing = [{ server_id = 3, weight = 2 }]
  lifecycle { ignore_changes = [balancing] }
}
`
	update := strings.Replace(initial, "round_robin", "least_conn", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: initial},
			{Config: update, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
				plancheck.ExpectResourceAction(address, plancheck.ResourceActionUpdate),
				addBalancingNode{&extra},
			}}, ExpectError: regexp.MustCompile("load-balancing nodes changed since planning")},
			{Config: update, Check: acctest.ComposeAggregateTestCheckFunc(
				acctest.TestCheckResourceAttr(address, "balancer_method", "least_conn"),
				acctest.TestCheckResourceAttr(address, "balancing.1.id", "b"),
				acctest.TestCheckResourceAttr(address, "node_count", "2"),
			)},
			{Config: update, ConfigPlanChecks: acctest.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectEmptyPlan()}}},
		},
	})
	if writes.Load() != 2 {
		t.Fatalf("expected one initial and one reviewed PUT, got %d", writes.Load())
	}
}
