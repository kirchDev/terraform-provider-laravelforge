package provider

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tfprotov6"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/tfversion"
)

// TestAccDatabaseResource drives laravelforge_database through create → import.
// Forge has no update endpoint for a database schema, so every input is
// replace-only and there is no in-place update step. user/password are
// write-only create inputs the API never returns, so they cannot round-trip
// through import and are verify-ignored.
func TestAccDatabaseResource(t *testing.T) {
	newMockForge(t, mockOpts{
		typeName: "database-schemas",
		defaults: map[string]any{
			"status":     "installed",
			"created_at": "2026-06-07T00:00:00Z",
			"updated_at": "2026-06-07T00:00:00Z",
		},
	})

	const rn = "laravelforge_database.test"
	const cfg = `
resource "laravelforge_database" "test" {
  organization = "kirchdev"
  server_id    = 1
  name         = "app_production"
  user         = "app_user"
  password     = "s3cret-pw"
}
`

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		Steps: []resource.TestStep{
			{ // create (with a database user provisioned alongside)
				Config: cfg,
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(rn, "name", "app_production"),
					resource.TestCheckResourceAttr(rn, "status", "installed"),
					resource.TestCheckResourceAttrSet(rn, "id"),
				),
			},
			{ // import: organization/server_id/database_id
				ResourceName:            rn,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"user", "password"},
				ImportStateIdFunc:       importIDFunc(rn, "organization", "server_id", "id"),
			},
		},
	})
}

func TestDatabaseClientCapabilities(t *testing.T) {
	server, err := testAccProtoV6ProviderFactories()["laravelforge"]()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		config         string
		needsWriteOnly bool
	}{
		{"database", `{"organization":"test","server_id":3,"name":"db","user":"app","password":"legacy-value"}`, false},
		{"database", `{"organization":"test","server_id":3,"name":"db","password":"legacy-value"}`, false},
		{"database", `{"organization":"test","server_id":3,"name":"db","user":"app","password_wo":"password-value"}`, true},
		{"database_user", `{"organization":"test","server_id":3,"name":"app","password":"legacy-value"}`, false},
		{"database_user", `{"organization":"test","server_id":3,"name":"app","password_wo":"password-value","password_wo_version":1}`, true},
		{"database_password", `{"organization":"test","server_id":3,"password_wo":"password-value","password_wo_version":1}`, true},
		{"security_rule", `{"organization":"test","server_id":3,"site_id":4,"name":"private"}`, false},
		{"security_rule", `{"organization":"test","server_id":3,"site_id":4,"name":"private","credentials":[{"username":"app","password":"password-value"}]}`, true},
	} {
		for _, enabled := range []bool{false, true} {
			resp, err := server.ValidateResourceConfig(t.Context(), &tfprotov6.ValidateResourceConfigRequest{
				TypeName:           "laravelforge_" + tc.name,
				Config:             &tfprotov6.DynamicValue{JSON: []byte(tc.config)},
				ClientCapabilities: &tfprotov6.ValidateResourceConfigClientCapabilities{WriteOnlyAttributesAllowed: enabled},
			})
			if err != nil {
				t.Fatal(err)
			}
			invalid, warned := false, false
			for _, d := range resp.Diagnostics {
				if strings.Contains(d.Detail+d.Summary, "-value") {
					t.Fatal("secret leaked through protocol diagnostics")
				}
				invalid = invalid || d.Severity == tfprotov6.DiagnosticSeverityError
				warned = warned || (d.Severity == tfprotov6.DiagnosticSeverityWarning && d.Summary == "Database password is stored in state")
			}
			if warned != (enabled && strings.Contains(tc.config, "legacy-value")) {
				t.Errorf("unexpected password warning on %s for write-only support %t", tc.name, enabled)
			}
			if invalid != (tc.needsWriteOnly && !enabled) {
				t.Errorf("%s write-only=%t client enabled=%t: unexpected diagnostics %v", tc.name, tc.needsWriteOnly, enabled, resp.Diagnostics)
			}
		}
	}
}

func TestAccDatabasePasswordMigration(t *testing.T) {
	mock := newMockForge(t, mockOpts{typeName: "databases", defaults: map[string]any{"status": "installed"}})
	const rn = "laravelforge_database.test"
	const original = `
resource "laravelforge_database" "test" {
  organization = "test"
  server_id = 3
  name = "db"
  user = "app"
  password = "mock-password"
}
`
	migrated := strings.Replace(original, "password =", "password_wo =", 1)
	adopted := strings.Replace(migrated, "}", "  backup_configuration_ids = [2,3]\n}", 1)
	inPlace := resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: original},
			{Config: migrated, ConfigPlanChecks: inPlace, Check: resource.ComposeAggregateTestCheckFunc(
				resource.TestCheckNoResourceAttr(rn, "password"), resource.TestCheckNoResourceAttr(rn, "password_wo"),
			)},
			{Config: adopted, ExpectError: regexp.MustCompile("Initial backup assignments cannot be edited")},
			{Config: migrated, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	for _, request := range mock.requests {
		if strings.HasPrefix(request, "PUT ") || strings.HasPrefix(request, "PATCH ") {
			t.Fatalf("unexpected schema mutation %s", request)
		}
	}
	if mock.nextID != 1 {
		t.Fatal("migration recreated a database")
	}
}

func TestAccDatabaseUserWriteOnly(t *testing.T) {
	newMockForge(t, mockOpts{
		typeName: "databaseUsers",
		defaults: map[string]any{"status": "installed"},
		onRead:   func(attrs map[string]any) { delete(attrs, "password"); delete(attrs, "database_ids") },
	})
	const rn = "laravelforge_database_user.test"
	const original = `
resource "laravelforge_database_user" "test" {
  organization = "test"
  server_id = 3
  name = "app"
  password_wo = "mock-password"
  password_wo_version = 1
  database_ids = [7]
  read_only = true
}
`
	rotated := strings.Replace(original, "version = 1", "version = 2", 1)
	const noPassword = `
resource "laravelforge_database_user" "test" {
  organization = "test"
  server_id = 3
  name = "replacement"
}
`
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: original, Check: resource.TestCheckNoResourceAttr(rn, "password_wo")},
			{Config: strings.Replace(rotated, "database_ids = [7]", "", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Confirm assignments before rotating")},
			{Config: strings.Replace(original, "read_only = true", "read_only = false", 1), PlanOnly: true, ExpectError: regexp.MustCompile("Read-only access cannot be edited")},
			{Config: rotated, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/1", ImportStateVerifyIgnore: []string{"password_wo_version", "read_only", "database_ids"}},
			{Config: noPassword, PlanOnly: true, ExpectError: regexp.MustCompile("Missing database password")},
		},
	})
}

func TestAccDatabasePasswordSync(t *testing.T) {
	mock := newMockForge(t, mockOpts{typeName: "databasePasswords", singleton: true})
	const rn = "laravelforge_database_password.test"
	const config = `
resource "laravelforge_database_password" "test" {
  organization = "test"
  server_id = 3
  password_wo = "mock-password"
  password_wo_version = 1
}
`
	newRevision := strings.Replace(config, "version = 1", "version = 2", 1)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
		TerraformVersionChecks:   []tfversion.TerraformVersionCheck{tfversion.SkipBelow(tfversion.Version1_11_0)},
		Steps: []resource.TestStep{
			{Config: config, Check: resource.TestCheckNoResourceAttr(rn, "password_wo")},
			{Config: strings.Replace(config, "mock-password", "ignored", 1), PlanOnly: true, ExpectNonEmptyPlan: false},
			{Config: newRevision, ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction(rn, plancheck.ResourceActionUpdate)}}},
			{ResourceName: rn, ImportState: true, ImportStateVerify: true, ImportStateId: "test/3/2", ImportStateVerifyIdentifierAttribute: "server_id"},
			{Config: newRevision, PlanOnly: true, ExpectNonEmptyPlan: false},
		},
	})
	mock.mu.Lock()
	defer mock.mu.Unlock()
	const write = "PUT /api/orgs/test/servers/3/database/password"
	if len(mock.requests) != 2 || mock.requests[0] != write || mock.requests[1] != write {
		t.Errorf("expected exactly two password writes, got %v", mock.requests)
	}
}

func TestAccDatabaseInitialAssignmentsRemainCreateOnly(t *testing.T) {
	for _, tc := range []struct{ name, before, after string }{
		{"grow", "[2]", "[2, 3]"},
		{"from-empty", "[]", "[2]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := newMockForge(t, mockOpts{typeName: "databases", defaults: map[string]any{"status": "installed"}})
			const rn = "laravelforge_database.test"
			cfg := func(ids string) string {
				return fmt.Sprintf(`
resource "laravelforge_database" "test" {
  organization = "test"
  server_id = 3
  name = "db"
  backup_configuration_ids = %s
}
`, ids)
			}
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testAccProtoV6ProviderFactories(),
				Steps: []resource.TestStep{
					{Config: cfg(tc.before), Check: resource.TestCheckResourceAttr(rn, "id", "1")},
					{Config: cfg(tc.after), ExpectError: regexp.MustCompile("Initial backup assignments cannot be edited")},
				},
			})
			mock.mu.Lock()
			defer mock.mu.Unlock()
			if mock.nextID != 1 {
				t.Fatal("changing the initial backup set must never recreate a database")
			}
		})
	}
}
