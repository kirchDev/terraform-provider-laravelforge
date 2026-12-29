package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestOrgVPCReadAndImport(t *testing.T) {
	const base = "/api/orgs/test/server-credentials/4/regions/eu%20west/vpcs"
	const item = base + "/network%3F1"
	const network = `{"data":{"id":"network?1","attributes":{"region":"Western Europe","name":"Backend","cidrBlock":"10.12.0.0/16","subnets":[{"id":"sub-a","name":"private","cidrBlock":"10.12.1.0/24"}]}}}`
	c := orgMock(t,
		orgExchange{"POST " + base, `{"name":"Backend"}`, 201, network},
		orgExchange{"GET " + item, "", 200, network},
		orgExchange{"GET " + item, "", 200, network},
		orgExchange{"GET " + item, "", 200, network},
		orgExchange{"GET " + item, "", 404, ""},
		orgExchange{"GET " + item, "", 404, ""},
	)
	r := &orgServerCredentialVpcResource{client: c}
	m := orgServerCredentialVpcResourceModel{
		Organization: types.StringValue("test"), Name: types.StringValue("Backend"), Credential: types.Int64Value(4),
		Region: types.StringValue("eu west"), Subnets: types.ListUnknown(orgVpcSubnetType),
	}
	created := orgCreate(t, r, &m)
	if m.ID.ValueString() != "network?1" || m.Region.ValueString() != "eu west" || m.ProviderRegion.ValueString() != "Western Europe" || m.CIDRBlock.ValueString() != "10.12.0.0/16" {
		t.Fatal("incorrect VPC identity or CIDR")
	}
	var imported orgServerCredentialVpcResourceModel
	state := orgImport(t, r, "test/4/eu west/network?1", &imported)
	if !created.Raw.Equal(state.Raw) {
		t.Fatal("VPC import did not recover state")
	}
	imported.Subnets = types.ListNull(orgVpcSubnetType)
	orgData(t, &orgServerCredentialVpcDataSource{client: c}, &imported)
	var subnets []orgVpcSubnetModel
	orgCheck(t, imported.Subnets.ElementsAs(t.Context(), &subnets, false))
	if len(subnets) != 1 || subnets[0].ID.ValueString() != "sub-a" || subnets[0].CIDRBlock.ValueString() != "10.12.1.0/24" {
		t.Fatal("subnet mapping lost provider fields")
	}
	resp := resource.ReadResponse{State: state}
	r.Read(t.Context(), resource.ReadRequest{State: state}, &resp)
	orgCheck(t, resp.Diagnostics)
	if !resp.State.Raw.IsNull() {
		t.Fatal("missing VPC retained in state")
	}
	// Forge offers no VPC DELETE. The HTTP mock would fail on any request.
	orgDelete(t, r, state)
}

func TestOrgImportInvalidIdentifiers(t *testing.T) {
	for _, test := range []struct {
		r  resource.ResourceWithImportState
		id string
	}{
		{&teamResource{}, "/7"},
		{&orgRoleResource{}, "test/non-numeric"},
		{&orgStorageProviderResource{}, "test/-1"},
		{&orgTeamInviteResource{}, "test/0/1"},
		{&orgTeamMemberResource{}, "test/3/"},
		{&orgTeamRecipeShareResource{}, "test/3"},
		{&orgTeamServerShareResource{}, "test/3/-1"},
		{&orgTeamServerCredentialShareResource{}, "../3/2"},
		{&recipeResource{}, "test/3/0"},
		{&orgServerCredentialVpcResource{}, "test/4//vpc"},
		{&orgServerCredentialVpcResource{}, "test/4/region/.."},
		{&orgServerCredentialVpcResource{}, "test/4/region/"},
	} {
		var resp resource.ImportStateResponse
		test.r.ImportState(t.Context(), resource.ImportStateRequest{ID: test.id}, &resp)
		if !resp.Diagnostics.HasError() || resp.Diagnostics.Errors()[0].Summary() != "Invalid import ID" {
			t.Errorf("%T accepted invalid import %q", test.r, test.id)
		}
	}
}
