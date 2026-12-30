package provider

import (
	"context"
	"errors"
	"fmt"
	"net/url"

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
	_ resource.Resource                   = (*teamResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*teamResource)(nil)
	_ resource.ResourceWithValidateConfig = (*teamResource)(nil)
	_ resource.ResourceWithConfigure      = (*teamResource)(nil)
	_ resource.ResourceWithImportState    = (*teamResource)(nil)
)

// NewTeamResource returns a new laravelforge_team resource.
func NewTeamResource() resource.Resource {
	return &teamResource{}
}

type teamResource struct {
	client *client.Client
}

type teamResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Users        types.Set    `tfsdk:"users"`
	Invites      types.Set    `tfsdk:"invites"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *teamResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (r *teamResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a team in a Forge organization. Import with `organization/team_id`. Import reads memberships but cannot reconstruct the original invitations.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the team.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Team name.",
				Required:            true,
			},
			"users": schema.SetNestedAttribute{
				MarkdownDescription: "Authoritative membership set. Omit to leave membership management to Forge or `laravelforge_org_team_member`. A rename preserves the current memberships and roles after a fresh read. An explicit empty set requests removal of all users. Combining this setting with `invites` is unsafe. Do not mix it with separate membership or invitation resources.",
				Optional:            true, Computed: true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Organization user ID.", Required: true},
					"role_id": schema.Int64Attribute{MarkdownDescription: "Role assigned to this member. Leave unset to let Forge select the role.", Optional: true},
				}},
			},
			"invites": schema.SetNestedAttribute{
				MarkdownDescription: "Initial invitations. To manage invitations later, omit this setting and use `laravelforge_org_team_invite`. Omitting it leaves earlier invitations intact. Mutually exclusive with `users` because joining would change membership.",
				Optional:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"email":   schema.StringAttribute{MarkdownDescription: "Email address of the invited user.", Required: true},
					"role_id": schema.Int64Attribute{MarkdownDescription: "Role to assign when the invitation is accepted.", Optional: true},
				}},
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

// With an omitted optional nested set, Core can propose a null set even
// after a refresh returned members. The framework then marks all computed
// fields unknown. Preserve refreshed state for that no-op only. In particular,
// keep updated_at unknown when the team really is changing.
func (r *teamResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, prior teamResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Organization.Equal(prior.Organization) && !config.Invites.Equal(prior.Invites) {
		if config.Invites.IsUnknown() || len(config.Invites.Elements()) != 0 {
			resp.Diagnostics.AddAttributeError(path.Root("invites"), "Initial team invitations cannot be edited", "Forge accepts these invitations only when creating the team. Omit invites and use laravelforge_org_team_invite to manage individual invitations. Import any pending invitations before applying.")
			return
		}
		if len(prior.Invites.Elements()) != 0 {
			resp.Diagnostics.AddAttributeWarning(path.Root("invites"), "Forgetting initial team invitations", "Pending invitations and existing team memberships will remain in Forge.")
		}
	}
	if config.Users.IsNull() && config.Organization.Equal(prior.Organization) &&
		config.Name.Equal(prior.Name) && config.Invites.Equal(prior.Invites) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
}

func (r *teamResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *teamResource) basePath(m *teamResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/teams", url.PathEscape(m.Organization.ValueString()))
}

func (r *teamResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	if !req.Config.Raw.IsFullyKnown() {
		resp.Diagnostics.AddError("Incomplete team configuration", "Resolve all membership and invitation values before applying the team configuration.")
		return
	}
	var state teamResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body, diags := teamBody(ctx, state.Name, state.Users, state.Invites)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	idStr, err := r.client.Write(ctx, "POST", r.basePath(&state), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge team", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected team ID", err.Error())
		return
	}
	state.ID = types.Int64Value(id)

	readErr := r.readInto(ctx, &state)
	if retainAcceptedCreate(ctx, req, resp, state.ID, types.StringNull(), readErr, "") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read team after create", readErr.Error())
	}
}

func (r *teamResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if errors.Is(err, errTeamMembers) {
		resp.Diagnostics.AddError("Unable to read Forge team members", err.Error())
		return
	}
	if retainPendingRead(ctx, req, resp, types.StringNull(), err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge team", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *teamResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if !req.Config.Raw.IsFullyKnown() {
		resp.Diagnostics.AddError("Incomplete team configuration", "Resolve all membership and invitation values before applying the team configuration.")
		return
	}
	var plan, prior teamResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if !configured(plan.Name) || !plan.Organization.Equal(prior.Organization) || !plan.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Invalid team update plan", "Refresh and verify the team identity and planned settings before applying.")
		return
	}
	// Only the plan reflects ignore_changes. Forgetting initial invitations
	// is local and must never replay them or change the team.
	if (!configured(plan.Users) || plan.Users.Equal(prior.Users)) && plan.Name.Equal(prior.Name) {
		plan.Users, plan.CreatedAt, plan.UpdatedAt = prior.Users, prior.CreatedAt, prior.UpdatedAt
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		return
	}
	current := prior
	members, err := r.readTeam(ctx, &current, true)
	if err != nil {
		resp.Diagnostics.AddError("Unable to preserve existing team memberships", err.Error())
		return
	}
	desired, atTarget, err := teamUpdateUsers(ctx, members, plan.Users)
	if err != nil {
		resp.Diagnostics.AddError("Unable to prepare team memberships", err.Error())
		return
	}
	if !current.Name.Equal(prior.Name) && !current.Name.Equal(plan.Name) ||
		!current.Users.Equal(prior.Users) && !atTarget && (configured(prior.Users) || configured(plan.Users)) {
		resp.Diagnostics.AddError("Team changed during apply", "The name, members or roles changed after planning. Refresh and review a new plan before updating this team. No changes were written.")
		return
	}
	if current.Name.Equal(plan.Name) && (!configured(plan.Users) || atTarget) {
		if atTarget {
			current.Users = plan.Users
		}
		current.Invites = plan.Invites
		resp.Diagnostics.Append(resp.State.Set(ctx, &current)...)
		return
	}
	body, diags := teamBody(ctx, plan.Name, desired, types.SetNull(teamInviteType))
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	itemPath := fmt.Sprintf("%s/%d", r.basePath(&plan), plan.ID.ValueInt64())
	expectedName := plan.Name
	if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge team", err.Error())
		return
	}
	actual, err := r.readTeam(ctx, &plan, true)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read team after update", err.Error())
		return
	}
	confirmed, err := teamUsersFromForge(ctx, actual, desired)
	if err != nil || !confirmed.Equal(desired) || !plan.Name.Equal(expectedName) {
		resp.Diagnostics.AddError("Unable to confirm updated team", "The membership, role assignments or team name differ from the request. Review the current team in Forge before retrying.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *teamResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge team", err.Error())
	}
}

// ImportState accepts "organization/team_id".
func (r *teamResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "id")
}

// readInto GETs the team identified by m and fills the computed fields. Single
// reads are org-level at /api/orgs/{org}/teams/{id} (the resource's links.self).
func (r *teamResource) readInto(ctx context.Context, m *teamResourceModel) error {
	_, err := r.readTeam(ctx, m, false)
	return err
}

func (r *teamResource) readTeam(ctx context.Context, m *teamResourceModel, verify bool) ([]client.RawResource, error) {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a teamAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "teams"); err != nil {
		return nil, err
	}
	if a.Name == "" {
		return nil, fmt.Errorf("missing team name in Forge response")
	}
	users, err := r.members(ctx, itemPath, verify)
	if err != nil {
		return nil, err
	}
	m.Users, err = teamUsersFromForge(ctx, users, m.Users)
	if err != nil {
		return nil, err
	}
	m.Name = types.StringValue(a.Name)
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return users, nil
}
