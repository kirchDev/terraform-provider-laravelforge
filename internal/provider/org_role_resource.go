package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                = (*orgRoleResource)(nil)
	_ resource.ResourceWithConfigure   = (*orgRoleResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*orgRoleResource)(nil)
	_ resource.ResourceWithImportState = (*orgRoleResource)(nil)
)

// NewOrgRoleResource returns a new laravelforge_org_role resource.
func NewOrgRoleResource() resource.Resource {
	return &orgRoleResource{}
}

type orgRoleResource struct {
	client *client.Client
}

// Role attributes do not include the permissions or the PUT-only description.
type orgRoleAttributes struct {
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type orgRoleResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Description  types.String `tfsdk:"description"`
	Permissions  types.Set    `tfsdk:"permissions"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *orgRoleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_role"
}

func (r *orgRoleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a custom role in a Forge organization. Import with `organization/role_id`. Import reads the assigned permissions, but Forge does not return the description.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.StringAttribute{
				MarkdownDescription: "ID of the role.",
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Role name.",
				Required:            true,
			},
			"permissions": schema.SetAttribute{
				MarkdownDescription: "Permission names such as `server:view` and `site:manage-deploys`. Omit to leave permissions unmanaged. Before a rename the provider preserves the current permission names and checks for concurrent changes. An explicit `[]` requests removal of optional permissions. Forge may retain mandatory permissions. Include those in the configured set.",
				Optional:            true, Computed: true, ElementType: types.StringType,
			},
			"description": schema.StringAttribute{
				MarkdownDescription: "Description sent by PUT after creation or on update. Forge does not return this value, so external changes cannot be detected.",
				Optional:            true,
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

// Preserve refreshed permissions and timestamps for an unmanaged set when
// the operator has not changed any other input.
func (r *orgRoleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var config, prior orgRoleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if config.Permissions.IsNull() && config.Organization.Equal(prior.Organization) &&
		config.Name.Equal(prior.Name) && config.Description.Equal(prior.Description) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
}

func (r *orgRoleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *orgRoleResource) basePath(m *orgRoleResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/roles", url.PathEscape(m.Organization.ValueString()))
}

func (r *orgRoleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var state orgRoleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body, diags := orgRoleBody(ctx, state.Name, state.Permissions)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}

	id, err := r.client.Write(ctx, "POST", r.basePath(&state), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge role", err.Error())
		return
	}
	if _, err := orgNumericID(id); err != nil {
		resp.Diagnostics.AddError("Unexpected Forge role ID", err.Error())
		return
	}
	state.ID = types.StringValue(id)
	// Permission checks must still fail closed after a successful POST.
	// An apply error can taint an existing role. Explain how to inspect it
	// without blindly granting access or submitting another creation.
	recovery := fmt.Sprintf(" Forge created role ID %s. Verify its effective permissions and description in Forge before assigning it. Check the current binding and any proposed replacement. Only if the role is absent from state, import %s/%s before retrying.", id, state.Organization.ValueString(), id)
	requested := state.Permissions

	// The creation request has no description field. Preserve the ID on
	// partial failure so the created role can be refreshed or destroyed.
	if !state.Description.IsNull() {
		// Forge can assign mandatory permissions during creation. Check what
		// was granted before sending the separate description update.
		current, err := r.permissions(ctx, r.basePath(&state)+"/"+id)
		if err != nil || (!requested.IsNull() && !requested.Equal(current)) {
			state.Description = types.StringNull()
			if err == nil {
				state.Permissions = current
				err = fmt.Errorf("the permissions returned by Forge differ from the requested set. Include any mandatory permissions in the configured set")
			}
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			resp.Diagnostics.AddError("Unable to preserve permissions on the new role", err.Error()+recovery)
			return
		}
		if requested.IsNull() && len(current.Elements()) > 0 {
			body, diags = orgRoleBody(ctx, state.Name, current)
			resp.Diagnostics.Append(diags...)
			if resp.Diagnostics.HasError() {
				return
			}
		}
		requested = current
		body["description"] = state.Description.ValueString()
		if _, err := r.client.Write(ctx, "PUT", r.basePath(&state)+"/"+id, body, nil); err != nil {
			state.Description = types.StringNull()
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			resp.Diagnostics.AddError("Unable to confirm the new Forge role description", err.Error()+recovery)
			return
		}
	}

	readErr := r.readInto(ctx, &state)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if readErr != nil {
		resp.Diagnostics.AddError("Unable to read role after create", readErr.Error()+recovery)
	} else if !requested.IsNull() && !requested.Equal(state.Permissions) {
		resp.Diagnostics.AddError("Unexpected permissions on the new role", "Include any mandatory permissions in the configured set."+recovery)
	}
}

func (r *orgRoleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state orgRoleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge role", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *orgRoleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior orgRoleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !req.Config.Raw.IsFullyKnown() {
		resp.Diagnostics.AddError("Unknown role settings", "Resolve the role settings before updating permissions.")
		return
	}

	if !configured(plan.Name) || !plan.Organization.Equal(prior.Organization) || !plan.ID.Equal(prior.ID) || plan.Description.IsUnknown() {
		resp.Diagnostics.AddError("Invalid role update plan", "Refresh and verify the role identity and planned settings before applying.")
		return
	}
	// A full PUT carries both the name and permissions. A saved plan may
	// outlive either. Only an unplanned permission set can use the fresh read.
	current := prior
	if err := r.readInto(ctx, &current); err != nil {
		resp.Diagnostics.AddError("Unable to preserve existing role permissions", err.Error())
		return
	}
	if !current.Name.Equal(prior.Name) && !current.Name.Equal(plan.Name) ||
		!current.Permissions.Equal(prior.Permissions) && !current.Permissions.Equal(plan.Permissions) && (configured(prior.Permissions) || configured(plan.Permissions)) {
		resp.Diagnostics.AddError("Role changed during apply", "The name or permissions changed after planning. Refresh and review a new plan before updating this role. No changes were written.")
		return
	}
	desired := plan.Permissions
	if !configured(desired) {
		desired = current.Permissions
	}
	if current.Name.Equal(plan.Name) && current.Permissions.Equal(desired) && plan.Description.Equal(prior.Description) {
		resp.Diagnostics.Append(resp.State.Set(ctx, &current)...)
		return
	}
	body, diags := orgRoleBody(ctx, plan.Name, desired)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Description.IsNull() || !prior.Description.IsNull() {
		// A string is required to clear an earlier configured value.
		body["description"] = plan.Description.ValueString()
	}
	itemPath := fmt.Sprintf("%s/%s", r.basePath(&plan), url.PathEscape(plan.ID.ValueString()))
	requestedName := plan.Name
	if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge role", err.Error())
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read role after update", err.Error())
		return
	}
	if !plan.Name.Equal(requestedName) || !plan.Permissions.Equal(desired) {
		resp.Diagnostics.AddError("Unable to confirm updated role", "The role name or permissions differ from the request. Review the current role in Forge and include any mandatory permissions in your configuration.")
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *orgRoleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state orgRoleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%s", r.basePath(&state), url.PathEscape(state.ID.ValueString()))
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge role", err.Error())
	}
}

// ImportState accepts "organization/role".
func (r *orgRoleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 2 || !validOrgSegment(parts[0]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"organization/role\".")
		return
	}
	if _, err := orgNumericID(parts[1]); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "The role ID must be a positive integer.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), parts[1])...)
}

func orgRoleBody(ctx context.Context, name types.String, permissions types.Set) (map[string]any, diag.Diagnostics) {
	body := map[string]any{"name": name.ValueString()}
	if permissions.IsNull() || permissions.IsUnknown() {
		return body, nil
	}
	names := make([]string, 0, len(permissions.Elements()))
	diags := permissions.ElementsAs(ctx, &names, false)
	if diags.HasError() {
		return nil, diags
	}
	slices.Sort(names)
	body["permissions"] = names
	return body, nil
}

func (r *orgRoleResource) readInto(ctx context.Context, m *orgRoleResourceModel) error {
	itemPath := fmt.Sprintf("%s/%s", r.basePath(m), url.PathEscape(m.ID.ValueString()))
	var a orgRoleAttributes
	id, err := r.client.Get(ctx, itemPath, &a)
	if err != nil {
		return err
	}
	if id != m.ID.ValueString() || a.Name == "" {
		return fmt.Errorf("missing role name or unexpected role ID in Forge response")
	}
	m.Permissions, err = r.permissions(ctx, itemPath)
	if err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}

func (r *orgRoleResource) permissions(ctx context.Context, itemPath string) (types.Set, error) {
	permissions, err := r.client.List(ctx, itemPath+"/permissions")
	if err != nil {
		// Only a missing role, never a failed subrequest, can remove state.
		return types.SetNull(types.StringType), fmt.Errorf("reading permissions of the existing role: %v", err)
	}
	return orgPermissionNames(ctx, permissions)
}

// Forge accepts permission names in write requests, while JSON:API links
// contain opaque IDs. Use the actual permission resources as the source.
func orgPermissionNames(ctx context.Context, permissions []client.RawResource) (types.Set, error) {
	names := make([]string, 0, len(permissions))
	for _, item := range permissions {
		var attrs permissionAttributes
		if err := item.Decode(&attrs); err != nil {
			return types.SetNull(types.StringType), err
		}
		if attrs.Name == "" || slices.Contains(names, attrs.Name) {
			return types.SetNull(types.StringType), fmt.Errorf("missing or duplicate Forge permission name")
		}
		names = append(names, attrs.Name)
	}
	return orgStringSet(ctx, names)
}
