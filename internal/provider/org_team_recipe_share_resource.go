package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- Link resource: shares an existing recipe with a team. No PUT exists, so
// any change recreates (all identity inputs are RequiresReplace). There is no
// single-share GET; Read lists the team's recipes and checks membership. ---

var (
	_ resource.Resource                = (*orgTeamRecipeShareResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgTeamRecipeShareResource)(nil)
	_ resource.ResourceWithImportState = (*orgTeamRecipeShareResource)(nil)
)

// NewOrgTeamRecipeShareResource returns a new laravelforge_org_team_recipe_share resource.
func NewOrgTeamRecipeShareResource() resource.Resource {
	return &orgTeamRecipeShareResource{}
}

type orgTeamRecipeShareResource struct {
	client *client.Client
}

type orgTeamRecipeShareResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	TeamID       types.Int64  `tfsdk:"team_id"`
	RecipeID     types.Int64  `tfsdk:"recipe_id"`
	Name         types.String `tfsdk:"name"`
	Script       types.String `tfsdk:"script"`
	User         types.String `tfsdk:"user"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *orgTeamRecipeShareResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_recipe_share"
}

func (r *orgTeamRecipeShareResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Shares an existing recipe with a team in a Laravel Forge organization. " +
			"Removing this share revokes access and leaves the recipe in Forge. Import with `organization/team_id/recipe_id`. " +
			"There is no update endpoint, so changing any attribute recreates the share.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"team_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the team the recipe is shared with.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"recipe_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the recipe to share with the team.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"name":       schema.StringAttribute{MarkdownDescription: "Name of the shared recipe.", Computed: true},
			"script":     schema.StringAttribute{MarkdownDescription: "Script executed by Forge. Its contents are stored in state.", Computed: true, Sensitive: true},
			"user":       schema.StringAttribute{MarkdownDescription: "User the recipe runs as.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Recipe creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Recipe last-update timestamp.", Computed: true},
		},
	}
}

func (r *orgTeamRecipeShareResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgTeamRecipeShareResource) basePath(m *orgTeamRecipeShareResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/teams/%d/recipes", url.PathEscape(m.Organization.ValueString()), m.TeamID.ValueInt64())
}

func (r *orgTeamRecipeShareResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state orgTeamRecipeShareResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"recipe_id": state.RecipeID.ValueInt64()}
	if _, err := r.client.Write(ctx, "POST", r.basePath(&state), body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to share Forge recipe with team", err.Error())
		return
	}

	readErr := waitForOrgTeamItem(ctx, r.client, func() error { return r.readInto(ctx, &state) })
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read recipe share after create", readErr.Error())
	}
}

func (r *orgTeamRecipeShareResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgTeamRecipeShareResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge recipe share", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is unreachable: every input is RequiresReplace (no PUT exists), so the
// framework always recreates instead of updating.
func (r *orgTeamRecipeShareResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan orgTeamRecipeShareResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read recipe share after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *orgTeamRecipeShareResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgTeamRecipeShareResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := deleteOrgTeamShare(ctx, r.client, r.basePath(&state), state.RecipeID.ValueInt64()); err != nil {
		resp.Diagnostics.AddError("Unable to unshare Forge recipe", err.Error())
	}
}

// ImportState accepts "organization/team_id/recipe_id".
func (r *orgTeamRecipeShareResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "team_id", "recipe_id")
}

// readInto lists the team's shared recipes and fills the computed fields from the
// one matching RecipeID. There is no single-share GET, so membership is checked
// against the index; a missing entry surfaces as a not-found error.
func (r *orgTeamRecipeShareResource) readInto(ctx context.Context, m *orgTeamRecipeShareResourceModel) error {
	share, err := readOrgTeamShare(ctx, r.client, m.Organization.ValueString(), m.TeamID.ValueInt64(), "recipes", m.RecipeID.ValueInt64())
	if err != nil {
		return err
	}
	var a recipeAttributes
	if err := share.Decode(&a); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Script = types.StringValue(a.Script)
	m.User = types.StringValue(a.User)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
