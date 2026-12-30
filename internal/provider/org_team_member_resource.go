package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                = (*orgTeamMemberResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgTeamMemberResource)(nil)
	_ resource.ResourceWithImportState = (*orgTeamMemberResource)(nil)
)

// NewOrgTeamMemberResource returns a new laravelforge_org_team_member resource.
func NewOrgTeamMemberResource() resource.Resource {
	return &orgTeamMemberResource{}
}

type orgTeamMemberResource struct {
	client *client.Client
}

type orgTeamMemberAttributes struct {
	Name      string  `json:"name"`
	Email     string  `json:"email"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type orgTeamMemberResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	TeamID       types.Int64  `tfsdk:"team_id"`
	ID           types.Int64  `tfsdk:"id"`
	RoleID       types.Int64  `tfsdk:"role_id"`
	Name         types.String `tfsdk:"name"`
	Email        types.String `tfsdk:"email"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *orgTeamMemberResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_member"
}

func (r *orgTeamMemberResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Adopts an existing Forge team membership, updates the assigned role and removes the member on destroy. " +
			"To add a member use `laravelforge_org_team_invite` or the `users` argument of `laravelforge_team`. " +
			"Avoid managing the same membership through both resources. Import with `organization/team_id/user_id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the team the membership belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the user whose membership is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"role_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the role assigned to the member within the team.",
				Required:            true,
			},
			"name":       schema.StringAttribute{MarkdownDescription: "Member's name.", Computed: true},
			"email":      schema.StringAttribute{MarkdownDescription: "Member's email address.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Membership creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Membership update timestamp.", Computed: true},
		},
	}
}

func (r *orgTeamMemberResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgTeamMemberResource) itemPath(m *orgTeamMemberResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/teams/%d/members/%d", url.PathEscape(m.Organization.ValueString()), m.TeamID.ValueInt64(), m.ID.ValueInt64())
}

// Create adopts an existing membership: there is no POST, so the member must
// already exist (via the invite flow). It PUTs the desired role onto that
// membership and reads it back.
func (r *orgTeamMemberResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan orgTeamMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"role_id": plan.RoleID.ValueInt64()}
	if _, err := r.client.Write(ctx, "PUT", r.itemPath(&plan), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to assign Forge team member role", err.Error())
		return
	}
	r.verifyAssignment(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Forge can accept an assignment while omitting role linkage from both
// membership endpoints. Keep the requested role only for that sparse case.
func (r *orgTeamMemberResource) verifyAssignment(ctx context.Context, m *orgTeamMemberResourceModel, diags *diag.Diagnostics) {
	requested := m.RoleID
	m.RoleID = types.Int64Unknown()
	if err := r.readInto(ctx, m); err != nil {
		diags.AddError("Unable to verify Forge team member", err.Error())
		return
	}
	if m.RoleID.IsUnknown() {
		m.RoleID = requested
		diags.AddWarning("Forge did not return the team role", "Forge accepted the assignment but neither membership endpoint supplied the role. The configured role is retained until Forge returns it.")
	} else if !requested.Equal(m.RoleID) {
		diags.AddError("Unexpected team member role", "Forge returned a different role after the assignment. Check the effective permissions before retrying.")
	}
}

func (r *orgTeamMemberResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgTeamMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge team member", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *orgTeamMemberResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan orgTeamMemberResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"role_id": plan.RoleID.ValueInt64()}
	if _, err := r.client.Write(ctx, "PUT", r.itemPath(&plan), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge team member", err.Error())
		return
	}
	r.verifyAssignment(ctx, &plan, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *orgTeamMemberResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgTeamMemberResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, r.itemPath(&state)); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge team member", err.Error())
	}
}

// ImportState accepts "organization/team_id/user_id".
func (r *orgTeamMemberResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "team_id", "id")
}

func (r *orgTeamMemberResource) readInto(ctx context.Context, m *orgTeamMemberResourceModel) error {
	item, err := r.client.GetResource(ctx, r.itemPath(m))
	if err != nil {
		return err
	}
	if id, err := orgNumericID(item.ID); err != nil || id != m.ID.ValueInt64() {
		return fmt.Errorf("unexpected team member ID in Forge response")
	}
	index := fmt.Sprintf("/api/orgs/%s/teams/%d/members", url.PathEscape(m.Organization.ValueString()), m.TeamID.ValueInt64())
	item, err = withRelationships(ctx, r.client, index, item, "role")
	if err != nil {
		return err
	}
	var a orgTeamMemberAttributes
	if err := item.Decode(&a); err != nil {
		return err
	}
	roleID, err := orgTeamRoleID(item, m.RoleID)
	if err != nil {
		return err
	}
	m.RoleID = roleID
	m.Name = types.StringValue(a.Name)
	m.Email = types.StringValue(a.Email)
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}
