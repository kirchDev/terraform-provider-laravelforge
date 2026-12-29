package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

func TestSiteMembershipAndRelationshipFallback(t *testing.T) {
	const detail = "GET /api/orgs/test/sites/9?include=tags"
	const list = "GET /api/orgs/test/sites?include=server,tags"
	const scoped = "GET /api/orgs/test/servers/3/sites?include=server,tags"
	const sparse = `{"data":{"type":"sites","id":"9","attributes":{"name":"detail"},"relationships":{"server":{"links":{"related":"server"}},"tags":{"data":[]}}}}`
	org, id, server := types.StringValue("test"), types.Int64Value(9), types.Int64Value(3)
	t.Run("find exact ID across pages and keep explicit empty tags", func(t *testing.T) {
		c := orgMock(t, orgExchange{detail, "", 200, sparse},
			orgExchange{list, "", 200, `{"data":[{"type":"sites","id":"3","relationships":{"server":{"data":{"id":"99"}}}}],"meta":{"next_cursor":"opaque+"}}`},
			orgExchange{"GET /api/orgs/test/sites?include=server%2Ctags&page%5Bcursor%5D=opaque%2B", "", 200, `{"data":[{"type":"sites","id":"9","attributes":{"name":"wrong"},"relationships":{"server":{"data":{"id":"3"}},"tags":{"data":[{"id":"7"}]}}}],"meta":{"next_cursor":"another"}}`})
		a, item, got, err := readSite(t.Context(), c, org, types.Int64Null(), id, true)
		if err != nil || !got.Equal(server) || a.Name == nil || *a.Name != "detail" || string(item.Relationships["tags"].Data) != "[]" {
			t.Fatalf("incorrect site or linkage: %v, %v", got, err)
		}
	})
	t.Run("optional enrichment denied", func(t *testing.T) {
		c := orgMock(t, orgExchange{detail, "", 200, sparse}, orgExchange{list, "", 403, ""})
		a, _, got, err := readSite(t.Context(), c, org, types.Int64Null(), id, true)
		if err != nil || !got.IsNull() || a.Name == nil || *a.Name != "detail" {
			t.Fatalf("optional server lookup discarded the site: %v", err)
		}
	})
	t.Run("explicit null", func(t *testing.T) {
		c := orgMock(t, orgExchange{detail, "", 200, `{"data":{"id":"9","attributes":{},"relationships":{"server":{"data":null}}}}`})
		_, _, got, err := readSite(t.Context(), c, org, types.Int64Null(), id, true)
		if err != nil || !got.IsNull() {
			t.Fatal("explicit null was not retained")
		}
	})
	for _, test := range []struct {
		name   string
		status int
		body   string
		valid  bool
	}{
		{"present in scoped list", 200, `{"data":[{"id":"9"}]}`, true},
		{"not on this server", 200, `{"data":[{"id":"1"}]}`, false},
		{"contradictory scope", 200, `{"data":[{"id":"9","relationships":{"server":{"data":{"id":"4"}}}}]}`, false},
		{"denied", 403, "", false}, {"not found", 404, "", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			c := orgMock(t, orgExchange{detail, "", 200, sparse}, orgExchange{scoped, "", test.status, test.body})
			_, _, got, err := readSite(t.Context(), c, org, server, id, true)
			if (err == nil) != test.valid || client.NotFound(err) || !got.Equal(server) {
				t.Fatalf("incorrect ownership result or state eviction: %v", err)
			}
		})
	}
}

func TestEventAndDeploymentEnrichment(t *testing.T) {
	const base = "GET /api/orgs/test/servers/3"
	c := orgMock(t,
		orgExchange{base + "/events/5", "", 200, `{"data":{"id":"5","attributes":{"description":"Started"},"relationships":{"initiator":{"links":{}},"site":{"data":null}}}}`},
		orgExchange{base + "/events?include=initiator,site", "", 200, `{"data":[{"id":"5","relationships":{"site":{"data":{"id":"9"}},"initiator":{"data":{"id":"41"}}}}]}`},
		orgExchange{base + "/sites/9/deployments/8", "", 200, `{"data":{"id":"8","attributes":{"status":"done"}}}`},
		orgExchange{base + "/deployments?include=initiator,site", "", 200, `{"data":[{"id":"8","relationships":{"site":{"data":{"id":"9"}},"initiator":{"data":{"id":"42"}}}}]}`},
		orgExchange{base + "/sites/9/deployments/2", "", 200, `{"data":{"id":"2","attributes":{"status":"done"}}}`},
		orgExchange{base + "/deployments?include=initiator,site", "", 200, `{"data":[]}`},
	)
	event := serverEventDataSourceModel{Organization: types.StringValue("test"), ServerID: types.Int64Value(3), ID: types.StringValue("5")}
	orgData(t, &serverEventDataSource{client: c}, &event)
	if !event.SiteID.IsNull() || event.InitiatorID.ValueString() != "41" || event.Description.ValueString() != "Started" {
		t.Fatal("incorrect event fallback")
	}
	for _, test := range []struct {
		id   int64
		want types.String
	}{{8, types.StringValue("42")}, {2, types.StringNull()}} {
		dep := siteDeploymentDataSourceModel{Organization: types.StringValue("test"), ServerID: types.Int64Value(3), SiteID: types.Int64Value(9), ID: types.Int64Value(test.id)}
		orgData(t, &siteDeploymentDataSource{client: c}, &dep)
		if !dep.InitiatorID.Equal(test.want) || dep.Status.ValueString() != "done" {
			t.Fatal("incorrect deployment fallback")
		}
	}
}

func TestTeamServerShareSparseLinkage(t *testing.T) {
	const share = "GET /api/orgs/test/teams/7/servers"
	const list = "GET /api/orgs/test/servers?include=tags,phpVersions"
	c := orgMock(t,
		orgExchange{share, "", 200, `{"data":[{"id":"3","relationships":{"tags":{"data":[]}}}]}`},
		orgExchange{"GET /api/orgs/test/servers/3", "", 200, `{"data":{"id":"3","attributes":{"name":"Web"},"relationships":{"tags":{"data":[{"id":"7"}]},"phpVersions":{"links":{}}}}}`},
		orgExchange{list, "", 200, `{"data":[{"id":"3","relationships":{"phpVersions":{"data":[{"id":"11"}]}}}]}`},
		orgExchange{share, "", 200, `{"data":[{"id":"3","attributes":{"name":"Web"},"relationships":{"tags":{"data":null}}}]}`},
		orgExchange{list, "", 403, ""},
	)
	m := orgTeamServerShareModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(7), ServerID: types.Int64Value(3)}
	r := orgTeamServerShareResource{client: c}
	if err := r.readInto(t.Context(), &m); err != nil || m.TagIDs.IsNull() || len(m.TagIDs.Elements()) != 0 || len(m.PHPVersionIDs.Elements()) != 1 || !m.PHPVersionIDs.Elements()[0].Equal(types.StringValue("11")) {
		t.Fatalf("incorrect share hydration: %v", err)
	}
	if err := r.readInto(t.Context(), &m); err != nil || !m.TagIDs.IsNull() || !m.PHPVersionIDs.IsNull() || m.Name.ValueString() != "Web" {
		t.Fatalf("unavailable relationships are not empty sets: %v", err)
	}
}

func TestTeamRoleFallbackAndAssignment(t *testing.T) {
	const get = "GET /api/orgs/test/teams/7/members"
	const put = "PUT /api/orgs/test/teams/7/members/3"
	const cfg = `{"organization":"test","team_id":7,"id":3,"role_id":8}`
	const sparse = `{"data":{"id":"3","attributes":{"name":"Sam"},"relationships":{"role":{"links":{}}}}}`
	c := orgMock(t,
		orgExchange{get + "/3", "", 200, sparse},
		orgExchange{get, "", 200, `{"data":[{"id":"3","relationships":{"role":{"data":{"type":"predefinedRoles","id":"8"}}}}]}`},
		orgExchange{get + "/3", "", 200, `{"data":{"id":"3","attributes":{},"relationships":{"role":{"data":null}}}}`},
		orgExchange{put, `{"role_id":8}`, 200, ""},
		orgExchange{get + "/3", "", 200, sparse},
		orgExchange{get, "", 403, ""},
		orgExchange{put, `{"role_id":8}`, 200, ""},
		orgExchange{get + "/3", "", 200, `{"data":{"id":"3","attributes":{},"relationships":{"role":{"data":{"id":"9"}}}}}`},
	)
	r := orgTeamMemberResource{client: c}
	m := orgTeamMemberResourceModel{Organization: types.StringValue("test"), TeamID: types.Int64Value(7), ID: types.Int64Value(3)}
	orgData(t, &orgTeamMemberDataSource{client: c}, &m)
	if m.RoleID.ValueInt64() != 8 || m.Name.ValueString() != "Sam" {
		t.Fatal("missing member role")
	}
	if err := r.readInto(t.Context(), &m); err != nil || !m.RoleID.IsNull() {
		t.Fatal("explicitly removed role retained")
	}
	out := serverCreate(t, &r, cfg)
	orgCheck(t, out.Diagnostics)
	orgCheck(t, out.State.Get(t.Context(), &m))
	if len(out.Diagnostics.Warnings()) != 1 || m.RoleID.ValueInt64() != 8 {
		t.Fatal("expected assignment warning for sparse responses")
	}
	out = serverCreate(t, &r, cfg)
	if !out.Diagnostics.HasError() {
		t.Fatal("accepted a different role after assignment")
	}
}

func TestLinksOnlyAndNullableTimestamps(t *testing.T) {
	c := orgMock(t,
		orgExchange{"GET /api/orgs/test/servers?include=tags", "", 200, `{"data":[{"type":"servers","id":"3","attributes":{"name":"Web"},"relationships":{"tags":{"links":{"related":"tags"}}}}]}`},
		orgExchange{"GET /api/orgs/test/servers/3/nginx/templates/5", "", 200, `{"data":{"id":"5","attributes":{"name":"Web","created_at":null,"updated_at":null}}}`})
	d := newCollectionDataSource("servers").(*collectionDataSource)
	d.client = c
	state := serverDataRead(t, d, `{"organization":"test","include":["tags"]}`)
	for _, key := range []string{"tags", "tag_ids"} {
		var got types.List
		orgCheck(t, state.GetAttribute(t.Context(), path.Root("servers").AtListIndex(0).AtName(key), &got))
		if !got.IsNull() {
			t.Fatalf("unexpected %s collection", key)
		}
	}
	template := nginxTemplateDataSourceModel{Organization: types.StringValue("test"), ServerID: types.Int64Value(3), ID: types.Int64Value(5)}
	orgData(t, &nginxTemplateDataSource{client: c}, &template)
	if !template.CreatedAt.IsNull() || !template.UpdatedAt.IsNull() {
		t.Fatal("null timestamps became non-null")
	}
}
func TestRelationshipScopeMismatch(t *testing.T) {
	const detail = "GET /api/orgs/test/servers/3/sites/9/deployments/8"
	const index = "GET /api/orgs/test/servers/3/deployments?include=initiator,site"
	for _, input := range []string{
		`{"data":[{"type":"deployments","id":"8","relationships":{"site":{"data":{"id":"99"}},"initiator":{"data":{"id":"12"}}}}]}`,
		`{"data":[{"type":"deployments","id":"8","relationships":{"server":{"data":{"id":"55"}},"initiator":{"data":{"id":"12"}}}}]}`,
		`{"data":[{"type":"events","id":"8","relationships":{"initiator":{"data":{"id":"12"}}}}]}`,
	} {
		c := orgMock(t, orgExchange{detail, "", 200, `{"data":{"type":"deployments","id":"8","attributes":{},"relationships":{"site":{"data":{"id":"9"}},"server":{"data":{"id":"3"}}}}}`}, orgExchange{index, "", 200, input})
		item, err := c.GetResource(t.Context(), detail[4:])
		if err != nil {
			t.Fatal(err)
		}
		_, err = withRelationships(t.Context(), c, index[4:], item, "initiator", "site", "server")
		if err == nil || client.NotFound(err) {
			t.Fatal("merged relationship from unrelated object or scope")
		}
	}
}

func TestOptionalCatalogAndTagNames(t *testing.T) {
	c := orgMock(t,
		orgExchange{"GET /api/predefined-roles/3", "", 200, `{"data":{"id":"3","attributes":{"name":"Admin"},"relationships":{"permissions":{"data":[{"id":"7"}]}}}}`},
		orgExchange{"GET /api/permissions", "", 403, ""},
		orgExchange{"GET /api/orgs/test/servers/3?include=tags", "", 200, `{"data":{"id":"3","attributes":{"name":"Web"},"relationships":{"tags":{"data":[{"type":"tags","id":"8"}]}}}}`},
	)
	role := predefinedRoleDataSourceModel{ID: types.Int64Value(3), Permissions: types.SetNull(types.StringType), PermissionIDs: types.SetNull(types.StringType)}
	orgData(t, &predefinedRoleDataSource{client: c}, &role)
	if !role.Permissions.IsNull() || len(role.PermissionIDs.Elements()) != 1 || role.Name.ValueString() != "Admin" {
		t.Fatal("unavailable catalog hid the base role or claimed no permissions")
	}
	state := serverDataRead(t, &serverDataSource{client: c}, `{"organization":"test","id":3}`)
	var tags types.Set
	orgCheck(t, state.GetAttribute(t.Context(), path.Root("tags"), &tags))
	if !tags.IsNull() {
		t.Fatal("unresolved tag names must be distinct from an empty set")
	}
	stateString(t, state, path.Root("name"), "Web")
}
