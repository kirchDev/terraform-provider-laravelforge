package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                = (*orgServerCredentialVpcResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*orgServerCredentialVpcResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgServerCredentialVpcResource)(nil)
	_ resource.ResourceWithImportState = (*orgServerCredentialVpcResource)(nil)
)

// NewOrgServerCredentialVpcResource returns a new laravelforge_org_server_credential_vpc resource.
func NewOrgServerCredentialVpcResource() resource.Resource {
	return &orgServerCredentialVpcResource{}
}

type orgServerCredentialVpcResource struct {
	client *client.Client
}

// Forge spells both network and subnet CIDRs as cidrBlock.
type orgVpcSubnet struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CIDRBlock string `json:"cidrBlock"`
}

type orgVpcSubnetModel struct {
	ID        types.String `tfsdk:"id"`
	Name      types.String `tfsdk:"name"`
	CIDRBlock types.String `tfsdk:"cidr_block"`
}

var orgVpcSubnetType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"id": types.StringType, "name": types.StringType, "cidr_block": types.StringType,
}}

type orgServerCredentialVpcAttributes struct {
	Name      string         `json:"name"`
	CIDRBlock string         `json:"cidrBlock"`
	Region    string         `json:"region"`
	Subnets   []orgVpcSubnet `json:"subnets"`
}

type orgServerCredentialVpcResourceModel struct {
	Organization   types.String `tfsdk:"organization"`
	Credential     types.Int64  `tfsdk:"credential"`
	Region         types.String `tfsdk:"region"`
	ProviderRegion types.String `tfsdk:"provider_region"`
	ID             types.String `tfsdk:"id"`
	Name           types.String `tfsdk:"name"`
	CIDRBlock      types.String `tfsdk:"cidr_block"`
	Subnets        types.List   `tfsdk:"subnets"`
}

func (r *orgServerCredentialVpcResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_server_credential_vpc"
}

func (r *orgServerCredentialVpcResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a VPC (private network) created at a server provider via a Forge organization's server credential and region. " +
			"Forge only supports creating and reading VPCs. Destroying or replacing this resource leaves the original network at the cloud provider. Import with `organization/credential/region/vpc_id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"credential": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server credential used to reach the provider.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"region": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Provider region the VPC is created in.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "ID of the VPC at the provider.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the VPC. Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"provider_region": schema.StringAttribute{MarkdownDescription: "Region reported by the provider. The `region` argument remains the lookup identifier.", Computed: true},
			"subnets": schema.ListNestedAttribute{
				MarkdownDescription: "Subnets reported by the cloud provider.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":         schema.StringAttribute{MarkdownDescription: "Provider subnet ID.", Computed: true},
					"name":       schema.StringAttribute{MarkdownDescription: "Provider subnet name.", Computed: true},
					"cidr_block": schema.StringAttribute{MarkdownDescription: "Subnet CIDR block.", Computed: true},
				}},
			},
			"cidr_block": schema.StringAttribute{
				MarkdownDescription: "CIDR block of the VPC.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *orgServerCredentialVpcResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() {
		return
	}
	if req.Plan.Raw.IsNull() {
		resp.Diagnostics.AddWarning("VPC will remain at the cloud provider", "Forge cannot delete VPCs. Destroy removes the VPC from state. Keep its import ID if you may need it again.")
		return
	}
	var prior, plan orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Name.Equal(prior.Name) || !plan.Organization.Equal(prior.Organization) || !plan.Credential.Equal(prior.Credential) || !plan.Region.Equal(prior.Region) {
		resp.Diagnostics.AddWarning("Replacing the VPC creates an additional network", "Forge cannot update or delete the original network. It will remain at the cloud provider after replacement.")
	}
}

func (r *orgServerCredentialVpcResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

// collectionPath is the index/create path (no vpcId).
func (r *orgServerCredentialVpcResource) collectionPath(m *orgServerCredentialVpcResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/server-credentials/%d/regions/%s/vpcs",
		url.PathEscape(m.Organization.ValueString()), m.Credential.ValueInt64(), url.PathEscape(m.Region.ValueString()))
}

// itemPath is the show path for a single VPC.
func (r *orgServerCredentialVpcResource) itemPath(m *orgServerCredentialVpcResourceModel) string {
	return fmt.Sprintf("%s/%s", r.collectionPath(m), url.PathEscape(m.ID.ValueString()))
}

func (r *orgServerCredentialVpcResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	configuredName := state.Name
	body := map[string]any{"name": configuredName.ValueString()}

	var created orgServerCredentialVpcAttributes
	id, err := r.client.Write(ctx, "POST", r.collectionPath(&state), body, &created)
	if !validOrgSegment(id) {
		if err != nil {
			resp.Diagnostics.AddError("Unable to create Forge VPC", err.Error())
		} else {
			resp.Diagnostics.AddError("Unexpected VPC ID", "Forge did not return a usable VPC ID. Check the provider before retrying the creation.")
		}
		return
	}
	// A successful POST already provisioned a network which Forge cannot
	// delete. Never taint that identity on a delayed or incomplete read.
	state.ID = types.StringValue(id)
	state.Subnets = types.ListNull(orgVpcSubnetType)
	if err == nil && created.Name != "" {
		if err := state.applyVpc(ctx, created); err != nil {
			resp.Diagnostics.AddWarning("Incomplete VPC details", "The VPC was created. Refresh to obtain its subnet details.")
		}
	}
	current := state
	if err := r.readInto(ctx, &current); err != nil {
		resp.Diagnostics.AddWarning("VPC created, refresh pending", "The network ID is recorded. Keep the existing resource and refresh to retry the read. "+err.Error())
	} else {
		state = current
	}
	// A cloud provider may normalize the display name. Surface this on
	// refresh, without making Core reject the successful create response.
	state.Name = configuredName
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *orgServerCredentialVpcResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// A newly created VPC can briefly be missing on the provider's read
	// endpoint. Confirm absence before forgetting a non-deletable network.
	first := true
	err := r.client.WaitFor(ctx, func() (bool, error) {
		err := r.readInto(ctx, &state)
		if first && client.NotFound(err) {
			first = false
			return false, nil
		}
		return err == nil, err
	})
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge VPC", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is unreachable: every attribute is RequiresReplace and the API has no
// update endpoint. It exists only to satisfy the resource.Resource interface.
func (r *orgServerCredentialVpcResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a state-only removal: the Forge API exposes no DELETE for VPCs, so
// the VPC is left in place at the provider and merely dropped from state.
func (r *orgServerCredentialVpcResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/credential/region/vpc_id".
func (r *orgServerCredentialVpcResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 4 || !validOrgSegment(parts[0]) || !validOrgSegment(parts[2]) || !validOrgSegment(parts[3]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"organization/credential/region/vpc_id\".")
		return
	}
	credential, err := orgNumericID(parts[1])
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "credential must be a positive integer.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("credential"), credential)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("region"), parts[2])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[3])...)
}

// readInto GETs the VPC identified by m and fills the computed fields.
func (r *orgServerCredentialVpcResource) readInto(ctx context.Context, m *orgServerCredentialVpcResourceModel) error {
	var a orgServerCredentialVpcAttributes
	id, err := r.client.Get(ctx, r.itemPath(m), &a)
	if err != nil {
		return err
	}
	if id != m.ID.ValueString() {
		return fmt.Errorf("unexpected VPC ID in the Forge response")
	}
	if a.Name == "" {
		return fmt.Errorf("missing VPC name in Forge response")
	}
	return m.applyVpc(ctx, a)
}

func (m *orgServerCredentialVpcResourceModel) applyVpc(ctx context.Context, a orgServerCredentialVpcAttributes) error {
	m.Name = types.StringValue(a.Name)
	m.CIDRBlock = types.StringValue(a.CIDRBlock)
	// Region selects the endpoint. Provider display names may differ from
	// the region identifier supplied to Forge and cannot replace that key.
	m.ProviderRegion = types.StringValue(a.Region)
	subnets := make([]orgVpcSubnetModel, 0, len(a.Subnets))
	for _, subnet := range a.Subnets {
		subnets = append(subnets, orgVpcSubnetModel{
			ID:        types.StringValue(subnet.ID),
			Name:      types.StringValue(subnet.Name),
			CIDRBlock: types.StringValue(subnet.CIDRBlock),
		})
	}
	value, diags := types.ListValueFrom(ctx, orgVpcSubnetType, subnets)
	if diags.HasError() {
		return fmt.Errorf("invalid Forge subnet data: %s", diags.Errors()[0].Summary())
	}
	m.Subnets = value
	return nil
}
