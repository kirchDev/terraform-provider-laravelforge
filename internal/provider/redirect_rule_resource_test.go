package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

const testForgeSitePath = "/api/orgs/test/servers/11/sites/22"

// Exercise the real transport and framework conversions without requiring
// TF_ACC, credentials or a network connection to Forge.
func siteAPIClient(t *testing.T, handler http.HandlerFunc) *client.Client {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return client.New(server.URL, "test")
}

func requireSiteBody(t *testing.T, req *http.Request, expected string) {
	t.Helper()
	var want map[string]any
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Errorf("invalid expected JSON: %v", err)
	}
	if actual := decodeBody(req); !reflect.DeepEqual(actual, want) {
		t.Errorf("unexpected request body for %s %s", req.Method, req.URL.EscapedPath())
	}
}

func TestRedirectRuleAcceptedWithoutID(t *testing.T) {
	const base = testForgeSitePath + "/redirect-rules"
	const row = `{"from":"^/a$","to":"/b","type":"redirect","status":"installed"}`
	for _, ambiguous := range []bool{false, true} {
		t.Run(fmt.Sprintf("ambiguous=%t", ambiguous), func(t *testing.T) {
			created, deleted := false, false
			var mu sync.Mutex
			c := siteAPIClient(t, func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch req.Method + " " + req.URL.Path {
				case "GET " + base:
					if !created {
						_, _ = fmt.Fprintf(w, `{"data":[{"id":"3","attributes":%s}]}`, row)
						return
					}
					second := ""
					if ambiguous {
						second = `,{"id":"6","attributes":` + row + `}`
					}
					_, _ = fmt.Fprintf(w, `{"data":[{"id":"3","attributes":%s},{"id":"4","attributes":{"from":"^/a$","to":"/b","type":"permanent"}},{"id":"5","attributes":%s}%s]}`, row, row, second)
				case "POST " + base:
					if created {
						t.Error("repeated create")
					}
					created = true
					requireSiteBody(t, req, `{"from":"^/a$","to":"/b","type":"redirect"}`)
					w.WriteHeader(http.StatusAccepted)
				case "GET " + base + "/5":
					if deleted {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					_, _ = fmt.Fprintf(w, `{"data":{"id":"5","attributes":%s}}`, row)
				case "DELETE " + base + "/5":
					deleted = true
					w.WriteHeader(http.StatusAccepted)
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			})
			r := &redirectRuleResource{client: c}
			resp := serverCreate(t, r, testSiteFields+`"from":"^/a$","to":"/b","type":"redirect"}`)
			if ambiguous {
				if !resp.Diagnostics.HasError() || !strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "multiple") {
					t.Fatalf("ambiguous response was adopted: %v", resp.Diagnostics)
				}
				return
			}
			checkServerDiags(t, resp.Diagnostics)
			var model redirectRuleResourceModel
			checkServerDiags(t, resp.State.Get(t.Context(), &model))
			if model.ID.ValueInt64() != 5 || model.Status.ValueString() != "installed" {
				t.Fatalf("incorrect rule %v", model)
			}
			var data redirectRuleDataSourceModel
			checkServerDiags(t, serverDataRead(t, &redirectRuleDataSource{client: c}, testSiteFields+`"id":5}`).Get(t.Context(), &data))
			if !data.From.Equal(model.From) || !data.Type.Equal(model.Type) {
				t.Fatalf("unexpected rule data %v", data)
			}
			var removed resource.DeleteResponse
			r.Delete(t.Context(), resource.DeleteRequest{State: resp.State}, &removed)
			checkServerDiags(t, removed.Diagnostics)
			mu.Lock()
			defer mu.Unlock()
			if !deleted {
				t.Error("rule not deleted")
			}
		})
	}
}

func redirectRuleRows(ids ...int) string {
	rows := make([]string, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, fmt.Sprintf(`{"id":"%d","attributes":{"from":"/%d","to":"/target,quoted","type":"redirect"}}`, id, id))
	}
	return `{"data":[` + strings.Join(rows, ",") + "]}"
}

func redirectRuleCSV(t *testing.T, w http.ResponseWriter, req *http.Request, order []int) {
	t.Helper()
	if req.Header.Get("Accept") != "text/csv" {
		t.Error("did not request the ordered CSV export")
	}
	w.Header().Set("Content-Type", "text/csv")
	_, _ = fmt.Fprint(w, "\uFEFFfrom,to,type\r\n")
	for _, id := range order {
		_, _ = fmt.Fprintf(w, "/%d,\"/target,quoted\",redirect\r\n", id)
	}
}

func TestRedirectRuleOrderLifecycle(t *testing.T) {
	const base = testForgeSitePath + "/redirect-rules"
	order := []int{1, 2, 3}
	writes := 0
	var mu sync.Mutex
	c := siteAPIClient(t, func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.Path {
		case "GET " + base:
			if req.URL.Query().Get("page[cursor]") == "next" {
				_, _ = fmt.Fprint(w, redirectRuleRows(3))
				return
			}
			_, _ = fmt.Fprint(w, strings.TrimSuffix(redirectRuleRows(1, 2), "}")+`,"meta":{"next_cursor":"next"}}`)
		case "GET " + base + "/export":
			redirectRuleCSV(t, w, req, order)
		case "PUT " + base + "/reorder":
			writes++
			if writes == 1 {
				requireSiteBody(t, req, `{"redirects":[3,1]}`)
				order = []int{3, 2, 1}
			} else {
				requireSiteBody(t, req, `{"redirects":[1,2,3]}`)
				order = []int{1, 2, 3}
			}
			w.WriteHeader(http.StatusAccepted)
		default:
			t.Errorf("unexpected %s %s", req.Method, req.URL)
			w.WriteHeader(400)
		}
	})
	r := &redirectRuleOrderResource{client: c}
	ctx := t.Context()
	resp := serverCreate(t, r, testSiteFields+`"redirects":[3,1]}`)
	checkServerDiags(t, resp.Diagnostics)
	read := func(state tfsdk.State, want []int64) {
		t.Helper()
		out := resource.ReadResponse{State: state}
		r.Read(ctx, resource.ReadRequest{State: state}, &out)
		checkServerDiags(t, out.Diagnostics)
		var got []int64
		checkServerDiags(t, out.State.GetAttribute(ctx, path.Root("redirects"), &got))
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order = %v, want %v", got, want)
		}
	}
	read(resp.State, []int64{3, 1})
	mu.Lock()
	order = []int{1, 3, 2}
	mu.Unlock()
	read(resp.State, []int64{1, 3})
	imported := serverImport(t, r, "test/11/22")
	read(imported, []int64{1, 3, 2})
	update := serverUpdate(t, r, resp.State, testSiteFields+`"redirects":[1,2,3]}`)
	checkServerDiags(t, update.Diagnostics)
	read(update.State, []int64{1, 2, 3})
	r.Delete(ctx, resource.DeleteRequest{State: update.State}, &resource.DeleteResponse{})
	mu.Lock()
	defer mu.Unlock()
	if writes != 2 {
		t.Fatalf("expected 2 writes, got %d", writes)
	}
}

func TestRedirectRuleOrderValidation(t *testing.T) {
	for _, ids := range [][]int64{{}, {0}, {-1, 2}, {3, 3}} {
		value, diags := types.ListValueFrom(t.Context(), types.Int64Type, ids)
		checkServerDiags(t, diags)
		if !validateRedirectOrder(value).HasError() {
			t.Errorf("accepted invalid order %v", ids)
		}
	}
	if validateRedirectOrder(types.ListUnknown(types.Int64Type)).HasError() {
		t.Fatal("unknown rule references must be allowed during planning")
	}
}

func TestRedirectRuleOrderMissingID(t *testing.T) {
	const base = testForgeSitePath + "/redirect-rules"
	r := &redirectRuleOrderResource{client: serverMockClient(t,
		serverAPIStep{"PUT " + base + "/reorder", `{"redirects":[3,1]}`, 202, ""},
		serverAPIStep{"GET " + base, "", 200, redirectRuleRows(2, 1)},
	)}
	res := serverCreate(t, r, testSiteFields+`"redirects":[3,1]}`)
	if !res.Diagnostics.HasError() || !res.State.Raw.IsNull() {
		t.Error("order accepted even though a selected rule does not belong to this site")
	}
}

func TestRedirectRuleOrderExportFailure(t *testing.T) {
	const base = testForgeSitePath + "/redirect-rules"
	for _, tc := range []struct {
		status int
		export string
	}{
		{404, ""}, {403, ""}, {200, "incorrect,header\n"}, {200, "from,to,type\n/a,/b\n"},
		{200, "from,to,type\n/1,\"/target,quoted\",redirect\n"},
	} {
		r := &redirectRuleOrderResource{client: serverMockClient(t,
			serverAPIStep{"GET " + base, "", 200, redirectRuleRows(1, 2)},
			serverAPIStep{"GET " + base + "/export", "", tc.status, tc.export},
		)}
		state := tfsdk.State(serverPlan(t, r, testSiteFields+`"redirects":[2,1]}`))
		out := resource.ReadResponse{State: state}
		r.Read(t.Context(), resource.ReadRequest{State: state}, &out)
		if !out.Diagnostics.HasError() || !out.State.Raw.Equal(state.Raw) {
			t.Error("an unusable CSV export must not remove or change the prior order")
		}
	}
}

func TestRedirectRuleOrderAmbiguousRules(t *testing.T) {
	const base = testForgeSitePath + "/redirect-rules"
	duplicate := strings.Replace(redirectRuleRows(1, 2), `"from":"/2"`, `"from":"/1"`, 1)
	r := &redirectRuleOrderResource{client: serverMockClient(t,
		serverAPIStep{"GET " + base, "", 200, duplicate},
	)}
	state := tfsdk.State(serverPlan(t, r, testSiteFields+`"redirects":[2,1]}`))
	out := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &out)
	if !out.Diagnostics.HasError() || !out.State.Raw.Equal(state.Raw) {
		t.Error("duplicate redirect rules must not be assigned an arbitrary order")
	}
}
func TestRedirectRuleImportAndRefresh(t *testing.T) {
	const read = "GET " + testForgeSitePath + "/redirect-rules/5"
	const prefix = `{"data":{"id":"5","attributes":{"from":"/source","to":"`
	const suffix = `","type":"permanent","status":"installed"}}}`
	r := &redirectRuleResource{client: serverMockClient(t,
		serverAPIStep{read, "", 200, prefix + "/old" + suffix},
		serverAPIStep{read, "", 200, prefix + "/new" + suffix},
		serverAPIStep{read, "", 403, `{"message":"sensitive-detail"}`},
		serverAPIStep{read, "", 200, `{"data":{"id":"6","attributes":{"to":"/different-rule"}}}`},
		serverAPIStep{read, "", 404, ""},
	)}
	state := serverImport(t, r, "test/11/22/5")
	stateString(t, state, path.Root("to"), "/old")
	refresh := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	stateString(t, refresh.State, path.Root("to"), "/new")
	for _, reason := range []string{"access denied", "wrong rule ID"} {
		resp := resource.ReadResponse{State: refresh.State}
		r.Read(t.Context(), resource.ReadRequest{State: refresh.State}, &resp)
		if !resp.Diagnostics.HasError() || !resp.State.Raw.Equal(refresh.State.Raw) || strings.Contains(resp.Diagnostics.Errors()[0].Detail(), "sensitive-detail") {
			t.Fatalf("expected a safe read error preserving state for %s", reason)
		}
	}
	missing := resource.ReadResponse{State: refresh.State}
	r.Read(t.Context(), resource.ReadRequest{State: refresh.State}, &missing)
	checkServerDiags(t, missing.Diagnostics)
	if !missing.State.Raw.IsNull() {
		t.Fatal("confirmed removal should clear redirect rule state")
	}
}
