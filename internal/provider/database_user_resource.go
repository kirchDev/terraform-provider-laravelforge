package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithValidateConfig = (*databaseUserResource)(nil)
	_ resource.Resource                   = (*databaseUserResource)(nil)
	_ resource.ResourceWithConfigure      = (*databaseUserResource)(nil)
	_ resource.ResourceWithImportState    = (*databaseUserResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*databaseUserResource)(nil)
)

// NewDatabaseUserResource returns a new laravelforge_database_user resource.
func NewDatabaseUserResource() resource.Resource {
	return &databaseUserResource{}
}

type databaseUserResource struct {
	client *client.Client
}

// Forge omits both credentials and database assignments from reads.
type databaseUserAttributes struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type databaseUserResourceModel struct {
	Organization      types.String `tfsdk:"organization"`
	ServerID          types.Int64  `tfsdk:"server_id"`
	ID                types.Int64  `tfsdk:"id"`
	Name              types.String `tfsdk:"name"`
	Password          types.String `tfsdk:"password"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
	DatabaseIDs       types.Set    `tfsdk:"database_ids"`
	ReadOnly          types.Bool   `tfsdk:"read_only"`
	Status            types.String `tfsdk:"status"`
	CreatedAt         types.String `tfsdk:"created_at"`
	UpdatedAt         types.String `tfsdk:"updated_at"`
}

func (r *databaseUserResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_user"
}

func (r *databaseUserResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Forge database user. Passwords and database assignments can change in place. Provide `password` or `password_wo` at creation. Import as `organization/server_id/database_user_id`. Forge omits the password, database assignments and read-only flag on read. Leave them unset after import to avoid changing them.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server the database user belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the database user.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the database user. Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "Database user password. Stored as sensitive state. Use `password_wo` to keep it out of state. Omit to leave the existing password unchanged.",
				Optional:            true,
				Sensitive:           true,
			},
			"password_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only database user password. Requires `password_wo_version` and OpenTofu or Terraform 1.11 or later.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"password_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision for `password_wo`. Increment it to rotate the password in place.",
				Optional:            true,
			},
			"database_ids": schema.SetAttribute{
				MarkdownDescription: "Supply the complete set of database IDs when rotating the password. Omit this argument without rotating the password to stop managing grants. An explicit empty set requests removal of all assignments. The API does not guarantee that this revokes all access. Reads omit grants. Verify the user's assignments directly in Forge after applying.",
				Optional:            true, ElementType: types.Int64Type,
			},
			"read_only": schema.BoolAttribute{
				MarkdownDescription: "Whether to grant read-only access at creation. After import the first configured value records this setting locally. A recorded value cannot be changed in place. Provision a separate user to change access safely.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Provisioning status.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last-update timestamp.", Computed: true},
		},
	}
}

func (r *databaseUserResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config databaseUserResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateDatabasePassword(config.Password, config.PasswordWO, config.PasswordWOVersion, false, true, &resp.Diagnostics)
	validateServerAssignmentIDs("database_ids", config.DatabaseIDs, &resp.Diagnostics)
	if req.ClientCapabilities.WriteOnlyAttributesAllowed && configured(config.Password) {
		resp.Diagnostics.AddAttributeWarning(path.Root("password"), "Database password is stored in state", "Use password_wo with password_wo_version to keep the password out of state. Setting the revision sends the supplied password to Forge.")
	}
}

func (r *databaseUserResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, state databaseUserResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	creating := req.State.Raw.IsNull()
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		creating = !state.Organization.Equal(plan.Organization) || !state.ServerID.Equal(plan.ServerID) || !state.Name.Equal(plan.Name)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if creating {
		validateDatabasePassword(config.Password, config.PasswordWO, config.PasswordWOVersion, true, true, &resp.Diagnostics)
		return
	}
	plan.checkUserUpdate(state, config, &resp.Diagnostics)
}

func (m databaseUserResourceModel) checkUserUpdate(prior, config databaseUserResourceModel, diags *diag.Diagnostics) {
	if configured(m.ReadOnly) {
		if prior.ReadOnly.IsNull() {
			diags.AddAttributeWarning(path.Root("read_only"), "Read-only setting cannot be verified", "Forge accepts read_only only at creation and does not report it. This value records the existing setting locally. Verify it in Forge before applying.")
		} else if !prior.ReadOnly.Equal(m.ReadOnly) {
			diags.AddAttributeError(path.Root("read_only"), "Read-only access cannot be edited", "Forge accepts read_only only at creation. Keep the existing setting or provision a separate database user and migrate access before removing the old account.")
		}
	}
	if configured(m.Password) && configured(m.PasswordWOVersion) {
		diags.AddError("Conflicting database passwords", "Configure either password or password_wo. Check ignored password revisions before applying.")
	}
	rotateWO := configured(m.PasswordWOVersion) && !m.PasswordWOVersion.Equal(prior.PasswordWOVersion)
	if rotateWO && (config.PasswordWO.IsNull() || !m.PasswordWOVersion.Equal(config.PasswordWOVersion)) {
		diags.AddAttributeError(path.Root("password_wo_version"), "Missing matching database password", "Supply the write-only password for the planned revision and review a new plan.")
	}
	rotating := rotateWO || (configured(m.Password) && !m.Password.Equal(prior.Password))
	if rotating && (m.DatabaseIDs.IsNull() || config.DatabaseIDs.IsNull()) {
		diags.AddAttributeError(path.Root("database_ids"), "Confirm assignments before rotating the password", "Forge does not report the grants of an existing database user. Supply the complete database_ids set to preserve access during rotation, or explicitly set [] to request revocation. Verify the actual assignments directly in Forge after applying.")
	}
}

func (r *databaseUserResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// basePath is the server-scoped collection path used for create/update/delete.
func (r *databaseUserResource) basePath(m *databaseUserResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/database/users", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

func (r *databaseUserResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseUserResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"name": plan.Name.ValueString()}
	var passwordWO types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &passwordWO)...)
	validateDatabasePassword(plan.Password, passwordWO, plan.PasswordWOVersion, true, true, &resp.Diagnostics)
	if plan.Password.IsUnknown() || passwordWO.IsUnknown() || plan.PasswordWOVersion.IsUnknown() {
		resp.Diagnostics.AddError("Unknown database password", "Provide a known password and revision before applying.")
	}
	databaseAssignmentIDs(ctx, body, "database_ids", plan.DatabaseIDs, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if !passwordWO.IsNull() {
		body["password"] = passwordWO.ValueString()
	} else {
		body["password"] = plan.Password.ValueString()
	}
	if !plan.ReadOnly.IsNull() && !plan.ReadOnly.IsUnknown() {
		body["read_only"] = plan.ReadOnly.ValueBool()
	}

	idStr, err := r.client.Write(ctx, "POST", r.basePath(&plan), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge database user", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected database user ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read database user after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseUserResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state databaseUserResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge database user", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Include the full planned grant set with a rotation. The raw configuration
// can differ from the plan when grants or a password revision are ignored.
func (r *databaseUserResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state, config databaseUserResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		plan.checkUserUpdate(state, config, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Password.IsUnknown() || plan.PasswordWOVersion.IsUnknown() {
		resp.Diagnostics.AddError("Unknown database password", "Provide a known password and revision before applying.")
		return
	}
	body := map[string]any{}
	if !plan.PasswordWOVersion.IsNull() && !plan.PasswordWOVersion.Equal(state.PasswordWOVersion) {
		validateDatabasePassword(plan.Password, config.PasswordWO, plan.PasswordWOVersion, true, true, &resp.Diagnostics)
		if config.PasswordWO.IsUnknown() {
			resp.Diagnostics.AddError("Unknown database password", "Provide a known password before applying.")
			return
		}
		body["password"] = config.PasswordWO.ValueString()
	} else if !plan.Password.IsNull() && !plan.Password.Equal(state.Password) {
		body["password"] = plan.Password.ValueString()
	}
	if _, rotating := body["password"]; rotating || !plan.DatabaseIDs.Equal(state.DatabaseIDs) {
		databaseAssignmentIDs(ctx, body, "database_ids", plan.DatabaseIDs, &resp.Diagnostics)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if len(body) > 0 {
		itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
		if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Forge database user", err.Error())
			return
		}
	}
	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		resp.Diagnostics.AddError("Unable to read database user after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseUserResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state databaseUserResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge database user", err.Error())
	}
}

// ImportState accepts "organization/server_id/database_user_id".
func (r *databaseUserResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// readInto GETs the database user identified by m and fills computed fields.
// The single-resource read path is server-scoped (per the resource's
// links.self), matching the create/update/delete collection scope.
func (r *databaseUserResource) readInto(ctx context.Context, m *databaseUserResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a databaseUserAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "databaseUsers"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	if m.ReadOnly.IsUnknown() {
		m.ReadOnly = types.BoolNull()
	}
	return nil
}
