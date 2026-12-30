package provider

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func configuredProvider(t *testing.T, model LaravelForgeProviderModel) provider.ConfigureResponse {
	t.Helper()
	p := New("test")()
	var schema provider.SchemaResponse
	p.Schema(t.Context(), provider.SchemaRequest{}, &schema)
	orgCheck(t, schema.Diagnostics)
	state := tfsdk.State{Schema: schema.Schema}
	orgCheck(t, state.Set(t.Context(), model))
	var response provider.ConfigureResponse
	p.Configure(t.Context(), provider.ConfigureRequest{Config: tfsdk.Config{Schema: schema.Schema, Raw: state.Raw}}, &response)
	return response
}

func TestConfigureUsesExplicitEndpointAndToken(t *testing.T) {
	t.Setenv("FORGE_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("FORGE_TOKEN", "unused")
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/proxy/api/user" || r.Header.Get("Authorization") != "Bearer synthetic" {
			t.Error("unexpected request destination or token")
		}
		writeJSONAPI(w, 200, "1", "users", map[string]any{})
	}))
	defer s.Close()
	for _, explicit := range []bool{true, false} {
		var m LaravelForgeProviderModel
		if explicit {
			m.Endpoint = types.StringValue(s.URL + "/proxy/")
			m.Token = types.StringValue("synthetic")
		} else {
			t.Setenv("FORGE_ENDPOINT", s.URL+"/proxy")
			t.Setenv("FORGE_TOKEN", "synthetic")
		}
		resp := configuredProvider(t, m)
		orgCheck(t, resp.Diagnostics)
		c, ok := resp.ResourceData.(*client.Client)
		if !ok || c != resp.DataSourceData {
			t.Fatal("expected one shared configured client")
		}
		if _, err := c.Get(t.Context(), "/api/user", nil); err != nil {
			t.Fatal(err)
		}
	}
}

func TestConfigureRejectsAmbiguousEndpoints(t *testing.T) {
	t.Setenv("FORGE_ENDPOINT", "http://127.0.0.1:1")
	t.Setenv("FORGE_TOKEN", "synthetic")
	reject := func(m LaravelForgeProviderModel) {
		t.Helper()
		resp := configuredProvider(t, m)
		if !resp.Diagnostics.HasError() || resp.ResourceData != nil || resp.DataSourceData != nil {
			t.Fatal("unexpected client configuration")
		}
		for _, d := range resp.Diagnostics {
			if strings.Contains(d.Summary()+d.Detail(), "synthetic") {
				t.Error("configuration value in diagnostic")
			}
		}
	}
	reject(LaravelForgeProviderModel{Endpoint: types.StringUnknown()})
	reject(LaravelForgeProviderModel{Token: types.StringUnknown()})
	reject(LaravelForgeProviderModel{Token: types.StringValue("")})
	for _, endpoint := range []string{"example.com", "ftp://example.com", "https://", "https://synthetic@example.com", "https://example.com?token=synthetic", "https://example.com#synthetic", "https://example.com#", "https://example.com?", "https://example.com/%zz"} {
		reject(LaravelForgeProviderModel{Endpoint: types.StringValue(endpoint)})
	}
	t.Setenv("FORGE_ENDPOINT", "https://synthetic@example.com")
	reject(LaravelForgeProviderModel{})
}
