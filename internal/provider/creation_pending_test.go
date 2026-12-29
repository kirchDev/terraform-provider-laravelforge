package provider

import (
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

// A successful GET with an indeterminate Supervisor status is not evidence
// that Forge finished the requested action. A later real status must still
// expose drift, even if a refresh previously observed an unavailable process.
func TestPendingProcessRuntime(t *testing.T) {
	const collection = "/api/orgs/test/servers/3/background-processes"
	const process = collection + "/88"
	const config = `{"organization":"test","server_id":3,"name":"queue","command":"work","user":"forge","processes":2,"running":%t}`
	for _, tc := range []struct {
		action, before string
		want           bool
	}{
		{"start", "stopped", true},
		{"stop", "running", false},
	} {
		t.Run(tc.action, func(t *testing.T) {
			var reads, actions atomic.Int32
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.RequestURI() {
				case "POST " + collection:
					requireSiteBody(t, req, `{"name":"queue","command":"work","user":"forge","processes":2}`)
					writeJSONAPI(w, 202, "88", "backgroundProcesses", nil)
				case "POST " + process + "/actions":
					requireSiteBody(t, req, fmt.Sprintf(`{"action":%q}`, tc.action))
					actions.Add(1)
					w.WriteHeader(202)
				case "GET " + process:
					status := tc.before
					switch reads.Add(1) {
					case 1, 9:
					case 2:
						w.WriteHeader(503)
						return
					case 3:
						status = "unknown"
					case 5:
						status = "backoff"
					case 7:
						status = "future-runtime"
					case 4, 6, 8, 10:
						w.WriteHeader(404)
						return
					default:
						t.Error("unexpected extra process read")
						w.WriteHeader(400)
						return
					}
					writeJSONAPI(w, 200, "88", "backgroundProcesses", map[string]any{"command": "work", "user": "forge", "processes": 2, "status": status, "created_at": "2026-03-01T10:00:00Z", "directory": nil})
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			read := pendingResourceReads(t, "laravelforge_server_background_process", fmt.Sprintf(config, tc.want))
			for _, status := range []string{"unknown", "backoff", "future-runtime", tc.before} {
				pending := status != tc.before
				var m map[string]tftypes.Value
				if err := read(false, pending).As(&m); err != nil || !m["status"].Equal(tftypes.NewValue(tftypes.String, status)) || !m["running"].Equal(tftypes.NewValue(tftypes.Bool, tc.want == pending)) || !m["id"].Equal(tftypes.NewValue(tftypes.Number, 88)) {
					t.Fatalf("inconsistent runtime after %s", status)
				}
				if read(pending, pending).IsNull() == pending {
					t.Fatalf("404 handling after %s lost the pending ID or concealed a later deletion", status)
				}
			}
			if actions.Load() != 1 {
				t.Fatal("runtime action was repeated")
			}
		})
	}
}

// Only installed and removing responses with a usable name can release a
// database binding. While installing, partial detail responses are expected.
func TestPendingDatabaseIdentity(t *testing.T) {
	const collection = "/api/orgs/test/servers/3/database/schemas"
	const config = `{"organization":"test","server_id":3,"name":"app"}`
	for _, final := range []string{"installed", "removing"} {
		t.Run(final, func(t *testing.T) {
			var reads atomic.Int32
			serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				switch req.Method + " " + req.URL.RequestURI() {
				case "POST " + collection:
					requireSiteBody(t, req, `{"name":"app"}`)
					writeJSONAPI(w, 202, "22", "databases", nil)
				case "GET " + collection + "/22":
					switch reads.Add(1) {
					case 1:
						w.WriteHeader(503)
					case 2:
						writeJSONAPI(w, 200, "22", "databases", map[string]any{"status": "installing"})
					case 3:
						writeJSONAPI(w, 200, "22", "databases", nil)
					case 4:
						writeJSONAPI(w, 200, "22", "databases", map[string]any{"status": final})
					case 5:
						writeJSONAPI(w, 200, "22", "unrelatedRecords", map[string]any{"status": final, "name": "other"})
					case 6, 8:
						w.WriteHeader(404)
					case 7:
						writeJSONAPI(w, 200, "22", "databases", map[string]any{"status": final, "name": "changed"})
					default:
						t.Error("unexpected extra read")
						w.WriteHeader(400)
					}
				default:
					t.Errorf("unexpected request %s %s", req.Method, req.URL)
					w.WriteHeader(400)
				}
			}))
			read := pendingResourceReads(t, "laravelforge_database", config)
			var m map[string]tftypes.Value
			if err := read(false, true).As(&m); err != nil || !m["name"].Equal(tftypes.NewValue(tftypes.String, "app")) {
				t.Fatal("sparse installing response changed the requested name")
			}
			for range 4 {
				read(true, true)
			}
			if err := read(false, false).As(&m); err != nil || !m["name"].Equal(tftypes.NewValue(tftypes.String, "changed")) || !m["status"].Equal(tftypes.NewValue(tftypes.String, final)) {
				t.Fatal("actual database drift or terminal status missing")
			}
			if !read(false, false).IsNull() {
				t.Fatal("deletion after confirmation was hidden")
			}
		})
	}
}
