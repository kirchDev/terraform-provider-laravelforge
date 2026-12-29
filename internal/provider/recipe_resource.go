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
	_ resource.Resource                = (*recipeResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*recipeResource)(nil)
	_ resource.ResourceWithConfigure   = (*recipeResource)(nil)
	_ resource.ResourceWithImportState = (*recipeResource)(nil)
)

// NewRecipeResource returns a new laravelforge_recipe resource.
func NewRecipeResource() resource.Resource {
	return &recipeResource{}
}

type recipeResource struct {
	client *client.Client
}

// recipeAttributes mirrors the JSON:API "attributes" of a recipe (read shape).
type recipeAttributes struct {
	Name      string `json:"name"`
	User      string `json:"user"`
	Script    string `json:"script"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type recipeResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.Int64  `tfsdk:"id"`
	TeamID       types.Int64  `tfsdk:"team_id"`
	Name         types.String `tfsdk:"name"`
	User         types.String `tfsdk:"user"`
	Script       types.String `tfsdk:"script"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *recipeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_recipe"
}

func (r *recipeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a reusable shell script in a Forge organization. Import with `organization/recipe_id` or `organization/recipe_id/team_id` if you know the original team.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the recipe.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"team_id": schema.Int64Attribute{
				MarkdownDescription: "Initial team to share this recipe with. Forge omits it on read. Supply the original ID on import if known. Omit this argument for later changes and manage shares with `laravelforge_org_team_recipe_share`.",
				Optional:            true,
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Recipe name.",
				Required:            true,
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "User the recipe runs as (`root` or `forge`).",
				Required:            true,
			},
			"script": schema.StringAttribute{
				MarkdownDescription: "Script executed by Forge. Its contents are stored in state.",
				Sensitive:           true,
				Required:            true,
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *recipeResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var prior, config recipeResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !prior.Organization.Equal(config.Organization) || config.TeamID.Equal(prior.TeamID) {
		return
	}
	if config.TeamID.IsNull() {
		resp.Diagnostics.AddAttributeWarning(path.Root("team_id"), "Forgetting the initial recipe share", "The share will remain in Forge. Import it as laravelforge_org_team_recipe_share for ongoing management.")
		return
	}
	resp.Diagnostics.AddAttributeError(path.Root("team_id"), "Initial recipe share cannot be edited", "Forge accepts team_id only when creating the recipe. Omit team_id and use laravelforge_org_team_recipe_share to add, import or remove a share. For an imported recipe, include a known original team ID in the import ID.")
}

func (r *recipeResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *recipeResource) basePath(m *recipeResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/recipes", url.PathEscape(m.Organization.ValueString()))
}

func (r *recipeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state recipeResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"name":   state.Name.ValueString(),
		"user":   state.User.ValueString(),
		"script": state.Script.ValueString(),
	}

	if !state.TeamID.IsNull() && !state.TeamID.IsUnknown() {
		body["team_id"] = state.TeamID.ValueInt64()
	}
	idStr, err := r.client.Write(ctx, "POST", r.basePath(&state), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge recipe", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected recipe ID", err.Error())
		return
	}
	state.ID = types.Int64Value(id)

	readErr := r.readInto(ctx, &state)
	if retainAcceptedCreate(ctx, req, resp, state.ID, types.StringNull(), readErr, "") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read recipe after create", readErr.Error())
	}
}

func (r *recipeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state recipeResourceModel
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
		resp.Diagnostics.AddError("Unable to read Forge recipe", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (m recipeResourceModel) mutableFields() map[string]attr.Value {
	return map[string]attr.Value{"name": m.Name, "user": m.User, "script": m.Script}
}

func (r *recipeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan recipeResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var prior recipeResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// UpdateRecipeRequest is partial. A rename must not replay the script.
	body, err := changedFields(plan.mutableFields(), prior.mutableFields())
	if err != nil {
		resp.Diagnostics.AddError("Invalid Forge recipe update", err.Error())
		return
	}
	if len(body) != 0 {
		itemPath := fmt.Sprintf("%s/%d", r.basePath(&plan), plan.ID.ValueInt64())
		if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Forge recipe", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read recipe after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *recipeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state recipeResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge recipe", err.Error())
	}
}

// The optional third component restores the create-only team selection.
func (r *recipeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if strings.Count(req.ID, "/") == 2 {
		importOrgIDs(ctx, req, resp, "id", "team_id")
		return
	}
	importOrgIDs(ctx, req, resp, "id")
}

// readInto GETs the recipe identified by m and fills the computed fields. Recipes
// are org-scoped: single reads live at /api/orgs/{org}/recipes/{id}.
func (r *recipeResource) readInto(ctx context.Context, m *recipeResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a recipeAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "recipes"); err != nil {
		return err
	}
	if a.Name == "" {
		return fmt.Errorf("missing recipe name in Forge response")
	}
	m.Name = types.StringValue(a.Name)
	m.User = types.StringValue(a.User)
	m.Script = types.StringValue(a.Script)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
