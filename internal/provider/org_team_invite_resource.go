package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                = (*orgTeamInviteResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgTeamInviteResource)(nil)
	_ resource.ResourceWithImportState = (*orgTeamInviteResource)(nil)
)

// NewOrgTeamInviteResource returns a new laravelforge_org_team_invite resource.
func NewOrgTeamInviteResource() resource.Resource {
	return &orgTeamInviteResource{}
}

type orgTeamInviteResource struct {
	client *client.Client
}

type orgTeamInviteAttributes struct {
	Email     string  `json:"email"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type orgTeamInviteResourceModel struct {
	Organization   types.String `tfsdk:"organization"`
	OrganizationID types.String `tfsdk:"organization_id"`
	TeamID         types.Int64  `tfsdk:"team_id"`
	ID             types.Int64  `tfsdk:"id"`
	RoleID         types.Int64  `tfsdk:"role_id"`
	Email          types.String `tfsdk:"email"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

func (r *orgTeamInviteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_invite"
}

func (r *orgTeamInviteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a pending invitation to a Laravel Forge team. Changing the email address or role replaces the invitation. After acceptance, remove this resource from configuration to avoid requesting another invitation. Import with `organization/team_id/invitation_id`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"organization_id": schema.StringAttribute{MarkdownDescription: "JSON:API organization ID when Forge includes the relationship.", Computed: true},
			"team_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the team to invite the member to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the invitation.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"role_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the role to grant the invited member. Changes recreate the invitation.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"email": schema.StringAttribute{
				MarkdownDescription: "Email address of the invited member. Changes recreate the invitation.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *orgTeamInviteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgTeamInviteResource) basePath(m *orgTeamInviteResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/teams/%d/invites", url.PathEscape(m.Organization.ValueString()), m.TeamID.ValueInt64())
}

func (r *orgTeamInviteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state orgTeamInviteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"role_id": state.RoleID.ValueInt64(),
		"email":   state.Email.ValueString(),
	}

	// Sending an invite is asynchronous. If Forge only acknowledges the
	// request, match a new invitation and never resend the email.
	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&state), body, func(item client.RawResource) (bool, error) {
		var invite orgTeamInviteAttributes
		if err := item.Decode(&invite); err != nil {
			return false, err
		}
		if !strings.EqualFold(invite.Email, state.Email.ValueString()) {
			return false, nil
		}
		role, err := orgTeamRoleID(item, state.RoleID)
		return state.RoleID.Equal(role), err
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge team invite", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected team invite ID", err.Error())
		return
	}
	state.ID = types.Int64Value(id)

	readErr := waitForOrgTeamItem(ctx, r.client, func() error { return r.readInto(ctx, &state) })
	if retainAcceptedCreate(ctx, req, resp, state.ID, types.StringNull(), readErr, "Check the existing invitation before sending any further email.") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read team invite after create", readErr.Error())
	}
}

func (r *orgTeamInviteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgTeamInviteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainPendingRead(ctx, req, resp, types.StringNull(), err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge team invite", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update can never run: every writable attribute is RequiresReplace and the API
// has no update endpoint. It exists only to satisfy the resource interface.
func (r *orgTeamInviteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Update not supported", "Forge team invitations cannot be updated in place; changes recreate the invitation.")
}

func (r *orgTeamInviteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgTeamInviteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge team invite", err.Error())
	}
}

// ImportState accepts "organization/team_id/invitation_id".
func (r *orgTeamInviteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "team_id", "id")
}

func (r *orgTeamInviteResource) readInto(ctx context.Context, m *orgTeamInviteResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	item, err := readTypedResource(ctx, r.client, itemPath, "teamInvitations")
	if err != nil {
		return err
	}
	id, err := orgNumericID(item.ID)
	if err != nil || id != m.ID.ValueInt64() {
		return fmt.Errorf("unexpected invitation ID in the Forge response")
	}
	if err := verifyRelationshipID(item, "team", m.TeamID); err != nil {
		return err
	}
	var a orgTeamInviteAttributes
	if err := item.Decode(&a); err != nil {
		return err
	}
	if a.Email == "" {
		return fmt.Errorf("missing team invitation email in Forge response")
	}
	item, err = withRelationships(ctx, r.client, r.basePath(m)+"?include=role,team,organization", item, "role", "team", "organization")
	if err != nil {
		return err
	}
	roleID, err := orgTeamRoleID(item, m.RoleID)
	if err != nil {
		return err
	}
	if err := verifyRelationshipID(item, "team", m.TeamID); err != nil {
		return err
	}
	organization, err := relatedID(item, "organization")
	if err != nil {
		return err
	}
	m.OrganizationID = organization
	m.RoleID = roleID
	// Keep the configured spelling if Forge normalizes an email address.
	if !configured(m.Email) || !strings.EqualFold(m.Email.ValueString(), a.Email) {
		m.Email = types.StringValue(a.Email)
	}
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}
