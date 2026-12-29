package provider

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type orgExchange struct {
	route    string
	request  string
	status   int
	response string
}

// The sequence catches retries of non-idempotent operations, use of a
// collection instead of a single endpoint, and extra calls after a failure.
func orgMock(t *testing.T, steps ...orgExchange) *client.Client {
	t.Helper()
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		route := r.Method + " " + r.URL.RequestURI()
		if len(steps) == 0 || route != steps[0].route {
			t.Errorf("unexpected Forge request %s", route)
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		step := steps[0]
		steps = steps[1:]
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		if step.request != "" {
			var got, want any
			if json.Unmarshal(data, &got) != nil || json.Unmarshal([]byte(step.request), &want) != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("incorrect request body for %s", route)
			}
		} else if len(data) != 0 {
			t.Errorf("unexpected request body for %s", route)
		}
		w.Header().Set("Content-Type", "application/vnd.api+json")
		w.WriteHeader(step.status)
		_, _ = io.WriteString(w, step.response)
	}))
	t.Cleanup(func() {
		server.Close()
		if len(steps) != 0 {
			t.Errorf("missing Forge request %s (%d exchanges left)", steps[0].route, len(steps))
		}
	})
	return client.New(server.URL, "mock")
}

func orgCheck(t *testing.T, diags diag.Diagnostics) {
	t.Helper()
	if diags.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diags.Errors())
	}
}

func orgPlan(t *testing.T, r resource.Resource, model any) tfsdk.Plan {
	t.Helper()
	var schema resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &schema)
	orgCheck(t, schema.Diagnostics)
	plan := tfsdk.Plan{Schema: schema.Schema}
	orgCheck(t, plan.Set(t.Context(), model))
	return plan
}

func orgCreate(t *testing.T, r resource.Resource, model any) tfsdk.State {
	t.Helper()
	plan := orgPlan(t, r, model)
	resp := resource.CreateResponse{State: tfsdk.State{Schema: plan.Schema}}
	r.Create(t.Context(), resource.CreateRequest{Config: tfsdk.Config(plan), Plan: plan}, &resp)
	orgCheck(t, resp.Diagnostics)
	orgCheck(t, resp.State.Get(t.Context(), model))
	return resp.State
}

func orgUpdate(t *testing.T, r resource.Resource, prior tfsdk.State, model, config any) tfsdk.State {
	t.Helper()
	plan := orgPlan(t, r, model)
	resp := resource.UpdateResponse{State: prior}
	r.Update(t.Context(), resource.UpdateRequest{Config: tfsdk.Config(orgPlan(t, r, config)), Plan: plan, State: prior}, &resp)
	orgCheck(t, resp.Diagnostics)
	orgCheck(t, resp.State.Get(t.Context(), model))
	return resp.State
}

func orgImport(t *testing.T, r resource.ResourceWithImportState, id string, model any) tfsdk.State {
	t.Helper()
	var schema resource.SchemaResponse
	r.Schema(t.Context(), resource.SchemaRequest{}, &schema)
	imported := resource.ImportStateResponse{State: tfsdk.State{Schema: schema.Schema, Raw: tftypes.NewValue(schema.Schema.Type().TerraformType(t.Context()), nil)}}
	r.ImportState(t.Context(), resource.ImportStateRequest{ID: id}, &imported)
	orgCheck(t, imported.Diagnostics)
	resp := resource.ReadResponse{State: imported.State}
	r.Read(t.Context(), resource.ReadRequest{State: imported.State}, &resp)
	orgCheck(t, resp.Diagnostics)
	orgCheck(t, resp.State.Get(t.Context(), model))
	return resp.State
}

func orgData(t *testing.T, d datasource.DataSource, model any) {
	t.Helper()
	var schema datasource.SchemaResponse
	d.Schema(t.Context(), datasource.SchemaRequest{}, &schema)
	orgCheck(t, schema.Diagnostics)
	input := tfsdk.State{Schema: schema.Schema}
	orgCheck(t, input.Set(t.Context(), model))
	resp := datasource.ReadResponse{State: tfsdk.State{Schema: schema.Schema}}
	d.Read(t.Context(), datasource.ReadRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: input.Raw}}, &resp)
	orgCheck(t, resp.Diagnostics)
	orgCheck(t, resp.State.Get(t.Context(), model))
}

func orgDelete(t *testing.T, r resource.Resource, state tfsdk.State) {
	t.Helper()
	var resp resource.DeleteResponse
	r.Delete(t.Context(), resource.DeleteRequest{State: state}, &resp)
	orgCheck(t, resp.Diagnostics)
}
