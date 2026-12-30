package provider

import (
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
)

// Exercise nested sets and a reference to a role ID that is unknown until apply.
func TestAccOrgRoleTeamAndCredentialShare(t *testing.T) {
	var mu sync.Mutex
	var roleName, teamName string
	var shared, roleDescriptionSet bool
	var invites int
	permissions := []map[string]any{}
	members := []map[string]any{}
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/vnd.api+json")
		send := func(data any) { _ = json.NewEncoder(w).Encode(map[string]any{"data": data}) }
		path := strings.TrimPrefix(r.URL.Path, "/api/orgs/test")
		switch r.Method + " " + path {
		case "POST /roles", "PUT /roles/8":
			body := decodeBody(r)
			roleName, _ = body["name"].(string)
			if _, sent := body["description"]; sent {
				if r.Method == "POST" || body["description"] != "Deploy staff" {
					t.Error("role description missing from PUT or sent on POST")
				}
				roleDescriptionSet = true
			}
			if r.Method == "PUT" {
				// Model an API that clears an omitted permission list.
				permissions = []map[string]any{}
			}
			if names, ok := body["permissions"].([]any); ok {
				if roleName == "Staff" && (len(names) != 1 || names[0] != "server:view") {
					t.Error("a rename changed unmanaged permissions")
				}
				permissions = nil
				for i, name := range names {
					permissions = append(permissions, map[string]any{"id": fmt.Sprint(i + 1), "attributes": map[string]any{"name": name}})
				}
			}
			writeJSONAPI(w, 200, "8", "customRoles", map[string]any{"name": roleName})
		case "GET /roles/8":
			if roleName == "" {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, "8", "customRoles", map[string]any{"name": roleName})
		case "GET /roles/8/permissions":
			send(permissions)
		case "DELETE /roles/8":
			roleName = ""
			w.WriteHeader(204)
		case "POST /teams", "PUT /teams/9":
			body := decodeBody(r)
			teamName, _ = body["name"].(string)
			if _, present := body["invites"]; present {
				if r.Method != "POST" {
					t.Error("invitations replayed during rename")
				}
				invites++
			}
			if r.Method == "PUT" {
				// A full-replacement endpoint discards an omitted membership set.
				members = []map[string]any{}
			}
			if users, ok := body["users"].([]any); ok {
				if r.Method == "PUT" && len(users) != 1 {
					t.Error("rename lost the accepted invitee")
				}
				members = []map[string]any{}
				for _, raw := range users {
					entry := raw.(map[string]any)
					role := entry["role"].(map[string]any)
					members = append(members, map[string]any{
						"id":            fmt.Sprint(entry["id"]),
						"relationships": map[string]any{"role": map[string]any{"data": map[string]any{"id": fmt.Sprint(role["id"])}}},
					})
				}
			}
			writeJSONAPI(w, 200, "9", "teams", map[string]any{"name": teamName})
		case "GET /teams/9":
			if teamName == "" {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, "9", "teams", map[string]any{"name": teamName})
		case "GET /teams/9/members":
			send(members)
		case "DELETE /teams/9":
			teamName = ""
			w.WriteHeader(204)
		case "POST /teams/9/server-credentials":
			if decodeBody(r)["credential_id"] != float64(13) {
				t.Error("missing team credential ID")
			}
			shared = true
			w.WriteHeader(201)
		case "GET /teams/9/server-credentials":
			if shared {
				send([]any{map[string]any{"id": "13", "attributes": map[string]any{"name": "Cloud", "provider": "aws", "in_use": true}}})
			} else {
				send([]any{})
			}
		case "DELETE /teams/9/server-credentials/13":
			shared = false
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const (
		role  = "laravelforge_org_role.ops"
		team  = "laravelforge_team.ops"
		share = "laravelforge_org_team_server_credential_share.ops"
	)
	config := func(name, permissions, users string) string {
		return fmt.Sprintf(`
resource "laravelforge_org_role" "ops" {
  organization = "test"
  name = "Deployers"
  description = "Deploy staff"
  permissions = %s
}
resource "laravelforge_team" "ops" {
  organization = "test"
  name = %q
  %s
  invites = [{email = "ops@example.org", role_id = tonumber(laravelforge_org_role.ops.id)}]
}
resource "laravelforge_org_team_server_credential_share" "ops" {
  organization = "test"
  team_id = laravelforge_team.ops.id
  credential_id = 13
}
data "laravelforge_org_team_server_credential_share" "ops" {
  organization = "test"
  team_id = laravelforge_team.ops.id
  credential_id = laravelforge_org_team_server_credential_share.ops.credential_id
  depends_on = [laravelforge_org_team_server_credential_share.ops]
}
`, permissions, name, users)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{
				Config:      config("Ops", `["server:view","site:manage-deploys"]`, `users = [{id = 7, role_id = tonumber(laravelforge_org_role.ops.id)}]`),
				ExpectError: regexp.MustCompile("Conflicting team membership settings"),
			},
			{
				Config: config("Ops", `["server:view","site:manage-deploys"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(role, "permissions.#", "2"),
					resource.TestCheckResourceAttr(role, "description", "Deploy staff"),
					resource.TestCheckResourceAttr(team, "users.#", "0"),
					resource.TestCheckResourceAttr(team, "invites.#", "1"),
					resource.TestCheckResourceAttr(share, "name", "Cloud"),
					resource.TestCheckResourceAttr("data."+share, "cloud_provider", "aws"),
				),
			},
			{
				// Accept the original invitation before the next refresh.
				PreConfig: func() {
					mu.Lock()
					defer mu.Unlock()
					members = append(members, map[string]any{"id": "12", "relationships": map[string]any{"role": map[string]any{"data": map[string]any{"id": "8"}}}})
				},
				Config: config("Support", `["server:view"]`, ""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(role, "permissions.#", "1"),
					resource.TestCheckResourceAttr(team, "name", "Support"),
					resource.TestCheckResourceAttr(team, "users.#", "1"),
				),
			},
			{
				Config: strings.Replace(config("Support", "null", ""), "Deployers", "Staff", 1),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(role, "permissions.#", "1"),
					resource.TestCheckResourceAttr(role, "name", "Staff"),
				),
			},
			// Changing the initial invitation would destroy unrelated shares.
			{Config: strings.Replace(config("Support", "null", ""), "ops@example.org", "another@example.org", 1), ExpectError: regexp.MustCompile("Initial team invitations cannot be edited")},
			{Config: strings.Replace(strings.Replace(config("Support", "null", ""), "Deployers", "Staff", 1), `invites = [{email = "ops@example.org", role_id = tonumber(laravelforge_org_role.ops.id)}]`, "", 1), Check: resource.ComposeAggregateTestCheckFunc(resource.TestCheckResourceAttr(team, "id", "9"), resource.TestCheckResourceAttr(team, "users.#", "1"))},
			{Config: strings.Replace(config("Support", "null", ""), "Deployers", "Staff", 1), ExpectError: regexp.MustCompile("Initial team invitations cannot be edited")},
			{ResourceName: role, ImportState: true, ImportStateVerify: true, ImportStateId: "test/8", ImportStateVerifyIgnore: []string{"description"}},
			{ResourceName: team, ImportState: true, ImportStateVerify: true, ImportStateId: "test/9", ImportStateVerifyIgnore: []string{"invites"}},
			{ResourceName: share, ImportState: true, ImportStateVerify: true, ImportStateId: "test/9/13", ImportStateVerifyIdentifierAttribute: "credential_id"},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if !roleDescriptionSet || invites != 1 || roleName != "" || teamName != "" || shared {
		t.Error("expected a single invitation batch and full teardown")
	}
}

func TestAccOrgStorageProviderWriteOnly(t *testing.T) {
	var mu sync.Mutex
	var name string
	var writes int
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.Method + " " + r.URL.Path {
		case "POST /api/orgs/test/storage-providers", "PUT /api/orgs/test/storage-providers/12":
			writes++
			body := decodeBody(r)
			name, _ = body["name"].(string)
			if _, ok := body["credentials_wo_version"]; ok {
				t.Error("Terraform revision sent to Forge")
			}
			if writes == 2 {
				if body["access_key"] != nil || body["secret_key"] != nil {
					t.Error("rename replayed key pair")
				}
			} else if body["access_key"] != "example" || body["secret_key"] != fmt.Sprintf("example-%d", (writes+1)/2) {
				t.Error("write-only pair missing or incorrect")
			}
			if r.Method == "PUT" {
				w.WriteHeader(202)
				return
			}
			writeJSONAPI(w, 201, "12", "storageProviders", map[string]any{"name": name})
		case "GET /api/orgs/test/storage-providers/12":
			if name == "" {
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, "12", "storageProviders", map[string]any{"name": name, "provider": "s3", "provider_name": "Amazon S3", "region": "eu-west-2", "assume_role": false})
		case "DELETE /api/orgs/test/storage-providers/12":
			name = ""
			w.WriteHeader(204)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(400)
		}
	}))
	const rn = "laravelforge_org_storage_provider.test"
	cfg := func(name string, version int) string {
		return fmt.Sprintf(`
resource "laravelforge_org_storage_provider" "test" {
  organization = "test"
  name = %q
  cloud_provider = "s3"
  region = "eu-west-2"
  access_key_wo = "example"
  secret_key_wo = "example-%d"
  credentials_wo_version = %d
}
`, name, version, version)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("Store", 1), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(rn, "access_key_wo"),
				resource.TestCheckNoResourceAttr(rn, "secret_key_wo"),
				resource.TestCheckNoResourceAttr(rn, "secret_key"),
				resource.TestCheckResourceAttr(rn, "credentials_wo_version", "1"),
			)},
			{Config: cfg("Renamed", 1), Check: resource.TestCheckResourceAttr(rn, "name", "Renamed")},
			{Config: cfg("Renamed", 2), Check: resource.TestCheckResourceAttr(rn, "credentials_wo_version", "2")},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/12", ImportStateVerifyIgnore: []string{"credentials_wo_version"}},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if writes != 3 || name != "" {
		t.Error("unexpected storage provider writes or incomplete teardown")
	}
}

func TestAccOrgVPC(t *testing.T) {
	mock := newMockForge(t, mockOpts{
		typeName: "vpcs",
		defaults: map[string]any{
			"region":    "Western Europe",
			"cidrBlock": "10.12.0.0/16",
			"subnets":   []any{map[string]any{"id": "sub-a", "name": "private", "cidrBlock": "10.12.1.0/24"}},
		},
	})
	const network = "laravelforge_org_server_credential_vpc.private"
	cfg := func(name string) string {
		return fmt.Sprintf(`
resource "laravelforge_org_server_credential_vpc" "private" {
  organization = "test"
  credential = 4
  region = "eu-west-2"
  name = %q
}
data "laravelforge_org_server_credential_vpc" "private" {
  organization = "test"
  credential = 4
  region = "eu-west-2"
  id = laravelforge_org_server_credential_vpc.private.id
}
`, name)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("Backend"), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(network, "id", "1"),
				resource.TestCheckResourceAttr(network, "region", "eu-west-2"),
				resource.TestCheckResourceAttr(network, "provider_region", "Western Europe"),
				resource.TestCheckResourceAttr(network, "subnets.0.id", "sub-a"),
				resource.TestCheckResourceAttr("data."+network, "subnets.0.cidr_block", "10.12.1.0/24"),
			)},
			{ResourceName: network, ImportState: true, ImportStateVerify: true, ImportStateId: "test/4/eu-west-2/1"},
			{Config: cfg("Internal"), Check: resource.TestCheckResourceAttr(network, "id", "2")},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if len(mock.store) != 2 {
		t.Error("replacing or forgetting a VPC should leave the cloud networks intact")
	}
	for _, request := range mock.requests {
		if strings.HasPrefix(request, "DELETE ") || strings.HasPrefix(request, "PUT ") {
			t.Errorf("Forge does not expose a VPC update or delete endpoint: %s", request)
		}
	}
}

func TestAccOrgRecipe(t *testing.T) {
	mock := newMockForge(t, mockOpts{
		typeName: "recipes",
		defaults: map[string]any{"created_at": "2026-01-01T10:00:00Z", "updated_at": "2026-01-01T10:00:00Z"},
		onRead:   func(attrs map[string]any) { delete(attrs, "team_id") },
	})
	const recipe = "laravelforge_recipe.deploy"
	cfg := func(name string, team int) string {
		return fmt.Sprintf(`
resource "laravelforge_recipe" "deploy" {
  organization = "test"
  name = %q
  user = "forge"
  script = "echo example"
  team_id = %d
}
data "laravelforge_recipe" "deploy" {
  organization = "test"
  id = laravelforge_recipe.deploy.id
}
`, name, team)
	}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg("Deploy", 5), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(recipe, "team_id", "5"),
				resource.TestCheckResourceAttr("data."+recipe, "user", "forge"),
			)},
			{Config: cfg("Release", 5), Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr(recipe, "id", "1"),
				resource.TestCheckResourceAttr(recipe, "name", "Release"),
				resource.TestCheckResourceAttr(recipe, "team_id", "5"),
			)},
			{ResourceName: recipe, ImportState: true, ImportStateVerify: true, ImportStateId: "test/1/5"},
			{Config: cfg("Release", 6), ExpectError: regexp.MustCompile("Initial recipe share cannot be edited")},
			{Config: strings.Replace(cfg("Release", 5), "team_id = 5", "", 1), Check: resource.TestCheckResourceAttr(recipe, "id", "1")},
			{ResourceName: recipe, ImportState: true, ImportStateVerify: true, ImportStateId: "test/1"},
			{Config: cfg("Release", 5), ExpectError: regexp.MustCompile("Initial recipe share cannot be edited")},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	if mock.nextID != 1 || len(mock.store) != 0 {
		t.Error("changing or forgetting team_id must never recreate a recipe")
	}
}

func TestAccVPCTransientReadAfterCreate(t *testing.T) {
	var mu sync.Mutex
	posts, gets := 0, 0
	const base = "/api/orgs/test/server-credentials/4/regions/eu-west-2/vpcs"
	serveForgeMock(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		attrs := map[string]any{"name": "Backend", "region": "eu-west-2", "cidrBlock": "10.0.0.0/16", "subnets": []any{}}
		switch {
		case r.Method == "POST" && r.URL.Path == base:
			posts++
			writeJSONAPI(w, 201, "vpc-"+strconv.Itoa(posts), "vpcs", attrs)
		case r.Method == "GET" && strings.HasPrefix(r.URL.Path, base+"/"):
			gets++
			if gets == 1 { // provider eventual consistency directly after creation
				w.WriteHeader(404)
				return
			}
			writeJSONAPI(w, 200, strings.TrimPrefix(r.URL.Path, base+"/"), "vpcs", attrs)
		default:
			w.WriteHeader(400)
		}
	}))
	const cfg = `
resource "laravelforge_org_server_credential_vpc" "private" {
  organization = "test"
  credential = 4
  region = "eu-west-2"
  name = "Backend"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{Config: cfg, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckResourceAttr("laravelforge_org_server_credential_vpc.private", "id", "vpc-1"),
				resource.TestCheckResourceAttr("laravelforge_org_server_credential_vpc.private", "cidr_block", "10.0.0.0/16"),
			)},
			{Config: cfg, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mu.Lock()
	defer mu.Unlock()
	if posts != 1 {
		t.Errorf("a transient read failure created %d VPCs at the provider", posts)
	}
}
