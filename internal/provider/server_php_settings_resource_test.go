package provider

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	acctest "github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

func TestServerPHPSettingsPartialUpdates(t *testing.T) {
	const execPath = serverPHPTestRoot + "max-execution-time"
	const uploadPath = serverPHPTestRoot + "max-upload-size"
	const cachePath = serverPHPTestRoot + "opcache"
	const config = `{"organization":"test","server_id":3,"max_execution_time":0,"max_upload_size":0,"memory_limit":125,"opcache":false}`
	readTime := serverAPIStep{"GET " + execPath, "", 200, `{"data":{"attributes":{"max_execution_time":0}}}`}
	readSize := serverAPIStep{"GET " + uploadPath, "", 200, `{"data":{"attributes":{"max_upload_size":0}}}`}
	readCache := serverAPIStep{"GET " + cachePath, "", 200, `{"data":{"attributes":{"opcache_enabled":false}}}`}
	c := serverMockClient(t,
		serverAPIStep{"PUT " + execPath, `{"max_execution_time":0,"max_upload_size":0,"memory_limit":125,"opcache":false}`, 202, ""},
		serverAPIStep{"GET " + execPath, "", 200, `{"data":{"attributes":{"max_execution_time":null}}}`}, readSize, readCache,
		readTime, readSize, readCache,
		serverAPIStep{"PUT " + execPath, `{"memory_limit":512}`, 202, ""},
		readTime, readSize, readCache,
		readTime,
		readTime,
	)
	r := NewServerPHPMaxExecutionTimeResource().(*serverPHPSettingsResource)
	r.client = c
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	var settings serverPHPSettings
	checkServerDiags(t, created.State.Get(t.Context(), &settings))
	if settings.MaxExecutionTime.IsNull() || settings.MaxUploadSize.IsNull() || settings.Opcache.IsNull() || settings.Opcache.ValueBool() || settings.MemoryLimit.ValueInt64() != 125 {
		t.Fatal("false, zero or memory limit did not round-trip")
	}
	updated := serverUpdate(t, r, created.State, strings.Replace(config, "125", "512", 1))
	checkServerDiags(t, updated.Diagnostics)
	checkServerDiags(t, updated.State.Get(t.Context(), &settings))
	if settings.MemoryLimit.ValueInt64() != 512 {
		t.Fatal("lost memory limit after write")
	}
	forgot := serverUpdate(t, r, updated.State, `{"organization":"test","server_id":3,"max_execution_time":0}`)
	checkServerDiags(t, forgot.Diagnostics)
	checkServerDiags(t, forgot.State.Get(t.Context(), &settings))
	if !settings.MemoryLimit.IsNull() || !settings.Opcache.IsNull() || !settings.MaxUploadSize.IsNull() {
		t.Fatal("optional settings were not forgotten")
	}
	imported := serverImport(t, r, "test/3")
	checkServerDiags(t, imported.Get(t.Context(), &settings))
	if !settings.MemoryLimit.IsNull() || settings.MaxExecutionTime.IsNull() {
		t.Fatal("PHP settings import invented values")
	}
}

func TestServerPHPUploadSizeComputedFallback(t *testing.T) {
	const endpoint = serverPHPTestRoot + "max-upload-size"
	const config = `{"organization":"test","server_id":3,"memory_limit":512}`
	read := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"max_upload_size":8}}}`}
	c := serverMockClient(t,
		serverAPIStep{"PUT " + endpoint, `{"memory_limit":512}`, 202, ""}, read,
		serverAPIStep{"PUT " + endpoint, `{"memory_limit":768}`, 202, ""}, read,
		serverAPIStep{"PUT " + endpoint, `{"max_upload_size":32}`, 202, ""},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"max_upload_size":32}}}`},
		serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"max_upload_size":null}}}`},
	)
	r := NewServerPhpMaxUploadSizeResource().(*serverPHPSettingsResource)
	r.client = c
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	var settings serverPHPSettings
	checkServerDiags(t, created.State.Get(t.Context(), &settings))
	if settings.MaxUploadSize.ValueInt64() != 8 {
		t.Fatal("did not read the current upload size")
	}
	updated := serverUpdate(t, r, created.State, `{"organization":"test","server_id":3,"max_upload_size":8,"memory_limit":768}`, strings.Replace(config, "512", "768", 1))
	checkServerDiags(t, updated.Diagnostics)
	resized := serverUpdate(t, r, updated.State, `{"organization":"test","server_id":3,"max_upload_size":32,"memory_limit":768}`)
	checkServerDiags(t, resized.Diagnostics)
	checkServerDiags(t, resized.State.Get(t.Context(), &settings))
	if settings.MaxUploadSize.ValueInt64() != 32 {
		t.Fatal("upload size was lost after empty 202")
	}
	imported := serverImport(t, r, "test/3")
	checkServerDiags(t, imported.Get(t.Context(), &settings))
	if !settings.MaxUploadSize.IsNull() || !settings.MemoryLimit.IsNull() {
		t.Fatal("null upload setting did not round-trip")
	}
}

func TestServerPHPOpcacheLifecycle(t *testing.T) {
	const endpoint = serverPHPTestRoot + "opcache"
	const config = `{"organization":"test","server_id":3}`
	on := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"opcache_enabled":true}}}`}
	off := serverAPIStep{"GET " + endpoint, "", 200, `{"data":{"attributes":{"opcache_enabled":false}}}`}
	c := serverMockClient(t,
		serverAPIStep{"POST " + endpoint, "", 202, ""}, off, on,
		off, off, on,
		serverAPIStep{"DELETE " + endpoint, "", 202, ""}, on, off,
		serverAPIStep{"DELETE " + endpoint, "", 404, ""},
	)
	r := &serverPHPOpcacheResource{client: c}
	created := serverCreate(t, r, config)
	checkServerDiags(t, created.Diagnostics)
	var m serverPHPOpcacheModel
	checkServerDiags(t, created.State.Get(t.Context(), &m))
	if !m.OpcacheEnabled.ValueBool() {
		t.Fatal("did not wait for enabled OPcache")
	}
	refresh := resource.ReadResponse{State: created.State}
	r.Read(t.Context(), resource.ReadRequest{State: created.State}, &refresh)
	checkServerDiags(t, refresh.Diagnostics)
	if !refresh.State.Raw.IsNull() {
		t.Fatal("disabled OPcache should be recreated on the next apply")
	}
	data := serverDataRead(t, &serverPHPOpcacheDataSource{client: c}, config)
	checkServerDiags(t, data.Get(t.Context(), &m))
	if m.OpcacheEnabled.IsNull() || m.OpcacheEnabled.ValueBool() {
		t.Fatal("disabled OPcache should return false")
	}
	imported := serverImport(t, r, "test/3")
	for range 2 {
		var deleted resource.DeleteResponse
		r.Delete(t.Context(), resource.DeleteRequest{State: imported}, &deleted)
		checkServerDiags(t, deleted.Diagnostics)
	}
}

func TestServerPHPSettingsValidation(t *testing.T) {
	for _, r := range []resource.ResourceWithValidateConfig{
		NewServerPHPMaxExecutionTimeResource().(resource.ResourceWithValidateConfig),
		NewServerPhpMaxUploadSizeResource().(resource.ResourceWithValidateConfig),
	} {
		var resp resource.ValidateConfigResponse
		r.ValidateConfig(t.Context(), resource.ValidateConfigRequest{Config: serverConfig(t, r, `{"max_upload_size":-1,"max_execution_time":-1,"memory_limit":124}`)}, &resp)
		if len(resp.Diagnostics.Errors()) != 3 {
			t.Errorf("wrong validation results for PHP settings: %v", resp.Diagnostics)
		}
	}
}

func TestAccServerPHPSettings(t *testing.T) {
	const endpoint = serverPHPTestRoot + "max-upload-size"
	var mu sync.Mutex
	writes := 0
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch req.Method + " " + req.URL.RequestURI() {
		case "GET " + endpoint:
			_, _ = io.WriteString(w, `{"data":{"id":"3","attributes":{"max_upload_size":32}}}`)
		case "PUT " + endpoint:
			writes++
			body := decodeBody(req)
			if len(body) != 1 || (writes == 1 && body["memory_limit"] != float64(256)) || (writes == 2 && body["memory_limit"] != float64(512)) {
				t.Error("unconfigured values were sent in a PHP settings update")
			}
			w.WriteHeader(202)
		default:
			t.Errorf("unexpected PHP settings call %s %s", req.Method, req.URL.RequestURI())
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_server_php_max_upload_size.test"
	const initial = `
resource "laravelforge_server_php_max_upload_size" "test" {
  organization = "test"
  server_id = 3
  memory_limit = 256
}
`
	updated := strings.Replace(initial, "256", "512", 1)
	acctest.Test(t, acctest.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []acctest.TestStep{
			{Config: initial, Check: acctest.TestCheckResourceAttr(rn, "max_upload_size", "32")},
			{Config: updated, Check: acctest.TestCheckResourceAttr(rn, "memory_limit", "512")},
			{Config: updated, PlanOnly: true, ExpectNonEmptyPlan: false},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3", ImportStateVerifyIdentifierAttribute: "server_id", ImportStateVerifyIgnore: []string{"memory_limit"}},
			{Config: strings.Replace(updated, "512", "124", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Invalid PHP setting")},
			{Config: strings.Replace(updated, "memory_limit = 512", "", 1), Check: acctest.TestCheckNoResourceAttr(rn, "memory_limit")},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != 2 {
		t.Errorf("expected two explicit PHP memory limit changes, got %d", writes)
	}
}

func TestServerPHPSettingsPlannedReadback(t *testing.T) {
	const before = `{"organization":"test","server_id":3,"max_execution_time":30,"max_upload_size":16,"memory_limit":256}`
	plan := strings.Replace(before, `"max_execution_time":30`, `"max_execution_time":45`, 1)
	// The plan ignores the memory change. A separate upload limit change
	// happens on the server after the plan is saved.
	config := strings.Replace(plan, `"memory_limit":256`, `"memory_limit":768`, 1)
	readTime := serverAPIStep{"GET " + serverPHPTestRoot + "max-execution-time", "", 200, `{"data":{"attributes":{"max_execution_time":45}}}`}
	readSize := serverAPIStep{"GET " + serverPHPTestRoot + "max-upload-size", "", 200, `{"data":{"attributes":{"max_upload_size":42}}}`}
	r := NewServerPHPMaxExecutionTimeResource().(*serverPHPSettingsResource)
	r.client = serverMockClient(t,
		serverAPIStep{"PUT " + serverPHPTestRoot + "max-execution-time", `{"max_execution_time":45}`, 202, ""},
		readTime, readSize, readTime, readSize,
	)
	updated := serverUpdate(t, r, tfsdk.State(serverPlan(t, r, before)), plan, config)
	checkServerDiags(t, updated.Diagnostics)
	if !updated.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
		t.Error("confirmation changed an untouched planned limit")
	}
	refreshed := resource.ReadResponse{State: updated.State}
	r.Read(t.Context(), resource.ReadRequest{State: updated.State}, &refreshed)
	checkServerDiags(t, refreshed.Diagnostics)
	if !refreshed.State.Raw.Equal(serverPlan(t, r, strings.Replace(plan, `"max_upload_size":16`, `"max_upload_size":42`, 1)).Raw) {
		t.Error("refresh did not observe the external upload limit")
	}
}

func TestServerPHPSettingsPlannedUploadFallback(t *testing.T) {
	r := NewServerPhpMaxUploadSizeResource().(*serverPHPSettingsResource)
	r.client = serverMockClient(t,
		serverAPIStep{"GET " + serverPHPTestRoot + "max-upload-size", "", 200, `{"data":{"attributes":{"max_upload_size":16}}}`},
	)
	const plan = `{"organization":"test","server_id":3,"max_upload_size":16}`
	created := serverCreate(t, r, plan, `{"organization":"test","server_id":3}`)
	checkServerDiags(t, created.Diagnostics)
	if !created.State.Raw.Equal(serverPlan(t, r, plan).Raw) {
		t.Fatal("lost the computed upload limit")
	}
}

func TestAccServerPHPSettingsIgnoredChanges(t *testing.T) {
	const config = `
resource "laravelforge_server_php_%s" "test" {
  organization       = "test"
  server_id          = 3
  max_execution_time = %d
  max_upload_size    = %d
  memory_limit       = %d
  opcache            = %t
  %s
}
`
	for _, tc := range []struct{ primary, other, prior string }{
		{"max_execution_time", "max_upload_size", "16"},
		{"max_upload_size", "max_execution_time", "30"},
	} {
		t.Run(tc.primary, func(t *testing.T) {
			var mu sync.Mutex
			values := map[string]any{}
			expected := []map[string]any{
				{"max_execution_time": float64(30), "max_upload_size": float64(16), "memory_limit": float64(256), "opcache": true},
				{tc.primary: float64(0)},
				{tc.other: float64(0), "memory_limit": float64(125), "opcache": false},
			}
			writes := 0
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				mu.Lock()
				defer mu.Unlock()
				switch req.Method + " " + req.URL.RequestURI() {
				case "PUT " + serverPHPTestRoot + strings.ReplaceAll(tc.primary, "_", "-"):
					body := decodeBody(req)
					if writes >= len(expected) || !reflect.DeepEqual(body, expected[writes]) {
						t.Errorf("unexpected PHP settings PUT %d: %v", writes+1, body)
						w.WriteHeader(http.StatusBadRequest)
						return
					}
					writes++
					maps.Copy(values, body)
					w.WriteHeader(http.StatusAccepted)
				case "GET " + serverPHPTestRoot + "max-execution-time", "GET " + serverPHPTestRoot + "max-upload-size":
					name := strings.ReplaceAll(strings.TrimPrefix(req.URL.Path, serverPHPTestRoot), "-", "_")
					writeJSONAPI(w, 200, "3", "settings", map[string]any{name: values[name]})
				case "GET " + serverPHPTestRoot + "opcache":
					writeJSONAPI(w, 200, "3", "settings", map[string]any{"opcache_enabled": values["opcache"]})
				default:
					t.Errorf("unexpected PHP request %s %s", req.Method, req.URL)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			rn := "laravelforge_server_php_" + tc.primary + ".test"
			ignore := fmt.Sprintf("lifecycle { ignore_changes = [%s, memory_limit, opcache] }", tc.other)
			ignored := fmt.Sprintf(config, tc.primary, 0, 0, 125, false, ignore)
			managed := fmt.Sprintf(config, tc.primary, 0, 0, 125, false, "")
			acctest.Test(t, acctest.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []acctest.TestStep{
					{Config: fmt.Sprintf(config, tc.primary, 30, 16, 256, true, "")},
					{Config: ignored, Check: acctest.ComposeAggregateTestCheckFunc(
						acctest.TestCheckResourceAttr(rn, tc.primary, "0"),
						acctest.TestCheckResourceAttr(rn, tc.other, tc.prior),
						acctest.TestCheckResourceAttr(rn, "memory_limit", "256"),
						acctest.TestCheckResourceAttr(rn, "opcache", "true"),
					)},
					{Config: ignored, PlanOnly: true},
					{Config: managed, Check: acctest.ComposeAggregateTestCheckFunc(
						acctest.TestCheckResourceAttr(rn, tc.other, "0"),
						acctest.TestCheckResourceAttr(rn, "memory_limit", "125"),
						acctest.TestCheckResourceAttr(rn, "opcache", "false"),
					)},
					{Config: managed, PlanOnly: true},
				},
			})
			mu.Lock()
			defer mu.Unlock()
			if writes != len(expected) {
				t.Errorf("expected %d settings writes, got %d", len(expected), writes)
			}
		})
	}
}
