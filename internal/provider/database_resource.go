package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// Database schemas have no update endpoint. Forge accepts an optional user,
// password and backup assignments only when creating the schema.
var (
	_ resource.Resource                   = (*databaseResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*databaseResource)(nil)
	_ resource.ResourceWithConfigure      = (*databaseResource)(nil)
	_ resource.ResourceWithImportState    = (*databaseResource)(nil)
	_ resource.ResourceWithValidateConfig = (*databaseResource)(nil)
)

// NewDatabaseResource returns a new laravelforge_database resource.
func NewDatabaseResource() resource.Resource {
	return &databaseResource{}
}

type databaseResource struct {
	client *client.Client
}

// Several server-scoped collections acknowledge changes before their item
// endpoint is ready. Poll GET only, including during initial propagation.
func waitForServerItem(ctx context.Context, c *client.Client, status *types.String, read func() error) error {
	return c.WaitFor(ctx, func() (bool, error) {
		if err := read(); err != nil {
			if client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		return serverItemReady(status.ValueString())
	})
}

// Keep a confirmed ID when a subsequent GET fails. Terraform can then remove
// the tainted item instead of issuing another blind create.
func preserveServerItem(ctx context.Context, resp *resource.CreateResponse, org types.String, serverID, id types.Int64) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), org)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), serverID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}

// databaseAttributes mirrors the JSON:API "attributes" of a database schema
// (read shape).
type databaseAttributes struct {
	Name      string `json:"name"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

type databaseResourceModel struct {
	Organization           types.String `tfsdk:"organization"`
	ServerID               types.Int64  `tfsdk:"server_id"`
	ID                     types.Int64  `tfsdk:"id"`
	Name                   types.String `tfsdk:"name"`
	User                   types.String `tfsdk:"user"`
	Password               types.String `tfsdk:"password"`
	PasswordWO             types.String `tfsdk:"password_wo"`
	BackupConfigurationIDs types.Set    `tfsdk:"backup_configuration_ids"`
	Status                 types.String `tfsdk:"status"`
	CreatedAt              types.String `tfsdk:"created_at"`
	UpdatedAt              types.String `tfsdk:"updated_at"`
}

func (r *databaseResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database"
}

func (r *databaseResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a database schema on a Laravel Forge server. Import as `organization/server_id/database_id`. Forge accepts the initial user, password and backup assignments only at creation. Removing these arguments leaves the server settings intact. Use `laravelforge_database_user` and `laravelforge_server_backup_configuration` for subsequent changes.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server to create the database on.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the database.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Database name of up to 63 characters. Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "Database user to create alongside the schema. Forge only accepts this when creating a database.",
				Optional:            true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "Initial password for `user` on older clients. Stored as sensitive state. Switching to `password_wo` removes it from current state without replacing the schema or rotating the password.",
				Optional:            true,
				Sensitive:           true,
			},
			"password_wo": schema.StringAttribute{
				MarkdownDescription: "Initial password for `user`, omitted from plan and state. Used only at creation. Changing this value alone has no effect. Requires OpenTofu or Terraform 1.11 or later.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"backup_configuration_ids": schema.SetAttribute{
				MarkdownDescription: "IDs of backup configurations to join at creation. Omit after import. For later changes manage `database_ids` on `laravelforge_server_backup_configuration`. Removing this setting only forgets the initial list.",
				Optional:            true, ElementType: types.Int64Type,
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Provisioning status.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last-update timestamp.", Computed: true},
		},
	}
}

// Creating a schema has side effects on independent database users and
// backup configurations. Changes to those relationships must never recreate
// the database, and a schema PUT is not part of the Forge API.
func (r *databaseResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var prior, config databaseResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() || !prior.Organization.Equal(config.Organization) || !prior.ServerID.Equal(config.ServerID) || !prior.Name.Equal(config.Name) {
		return
	}
	if !config.BackupConfigurationIDs.Equal(prior.BackupConfigurationIDs) {
		if config.BackupConfigurationIDs.IsNull() {
			resp.Diagnostics.AddAttributeWarning(path.Root("backup_configuration_ids"), "Forgetting initial backup assignments", "Existing backup assignments will remain in Forge. Manage them with laravelforge_server_backup_configuration.database_ids.")
		} else {
			resp.Diagnostics.AddAttributeError(path.Root("backup_configuration_ids"), "Initial backup assignments cannot be edited", "Omit backup_configuration_ids on an existing database. To add or remove a database from a schedule, import or update laravelforge_server_backup_configuration and manage its complete database_ids list.")
		}
	}
	for _, field := range []struct {
		key       string
		old, next types.String
	}{{"user", prior.User, config.User}, {"password", prior.Password, config.Password}} {
		if field.next.IsNull() || field.old.Equal(field.next) || field.key == "password" && config.User.IsNull() {
			continue
		}
		if field.old.IsNull() {
			resp.Diagnostics.AddAttributeWarning(path.Root(field.key), "Recording initial database credentials", "Forge cannot retrieve the original creation settings. This value is recorded locally only. Manage the live account with laravelforge_database_user.")
			continue
		}
		resp.Diagnostics.AddAttributeError(path.Root(field.key), "Initial database credentials cannot be edited", "Use laravelforge_database_user to manage an existing user, its password and schema grants. Omit the creation-only credentials here without deleting the database.")
	}
}

func (r *databaseResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config databaseResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.Name.IsUnknown() && utf8.RuneCountInString(config.Name.ValueString()) > 63 {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid database name", "Use a name of at most 63 characters.")
	}
	if config.User.IsNull() && configured(config.Password) {
		resp.Diagnostics.AddAttributeWarning(path.Root("password"), "Unused legacy database password", "Forge ignores the password without a user. Omit this argument to remove it from current state.")
	}
	if config.User.IsNull() && configured(config.PasswordWO) {
		resp.Diagnostics.AddAttributeError(path.Root("user"), "Missing database user", "Configure user when providing password_wo.")
	}
	validateDatabasePassword(config.Password, config.PasswordWO, types.Int64Null(), false, false, &resp.Diagnostics)
	validateServerAssignmentIDs("backup_configuration_ids", config.BackupConfigurationIDs, &resp.Diagnostics)
	if req.ClientCapabilities.WriteOnlyAttributesAllowed && configured(config.Password) {
		resp.Diagnostics.AddAttributeWarning(path.Root("password"), "Database password is stored in state", "Use password_wo for new configurations. Switching an existing database to password_wo removes the password from current state without replacing the schema or rotating its password.")
	}
}

func validateServerAssignmentIDs(name string, values types.Set, diags *diag.Diagnostics) {
	for _, raw := range values.Elements() {
		if raw.IsUnknown() {
			continue
		}
		if id, ok := raw.(types.Int64); !ok || id.ValueInt64() <= 0 {
			diags.AddAttributeError(path.Root(name), "Invalid assignment", "IDs must be positive integers.")
			return
		}
	}
}

// Keep omitted assignments distinct from an explicit empty array.
func databaseAssignmentIDs(ctx context.Context, body map[string]any, key string, set types.Set, diags *diag.Diagnostics) {
	if set.IsNull() {
		return
	}
	if set.IsUnknown() {
		diags.AddAttributeError(path.Root(key), "Unknown assignments", "Provide known IDs before applying.")
		return
	}
	ids := make([]int64, 0, len(set.Elements()))
	diags.Append(set.ElementsAs(ctx, &ids, false)...)
	for _, id := range ids {
		if id <= 0 {
			diags.AddAttributeError(path.Root(key), "Invalid assignment", "IDs must be positive integers.")
			return
		}
	}
	slices.Sort(ids)
	body[key] = ids
}

func (r *databaseResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *databaseResource) basePath(m *databaseResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/database/schemas", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

func (r *databaseResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan databaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{"name": plan.Name.ValueString()}
	if !plan.User.IsNull() && !plan.User.IsUnknown() {
		body["user"] = plan.User.ValueString()
	}
	var passwordWO types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo"), &passwordWO)...)
	validateDatabasePassword(plan.Password, passwordWO, types.Int64Null(), false, false, &resp.Diagnostics)
	if passwordWO.IsUnknown() || plan.Password.IsUnknown() || plan.User.IsUnknown() {
		resp.Diagnostics.AddError("Unknown database credentials", "Provide a known database user and password before applying.")
	}
	databaseAssignmentIDs(ctx, body, "backup_configuration_ids", plan.BackupConfigurationIDs, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(plan.User) {
		if !passwordWO.IsNull() {
			body["password"] = passwordWO.ValueString()
		} else if !plan.Password.IsNull() {
			body["password"] = plan.Password.ValueString()
		}
	}

	idStr, err := r.client.Write(ctx, "POST", r.basePath(&plan), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge database", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected database ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read database after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state databaseResourceModel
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
		resp.Diagnostics.AddError("Unable to read Forge database", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Forge cannot mutate an existing schema. Adopting creation-only inputs after
// import or dropping a legacy password updates the local record only.
func (r *databaseResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan databaseResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read database after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *databaseResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state databaseResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge database", err.Error())
	}
}

// ImportState accepts "organization/server_id/database_id".
func (r *databaseResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// readInto GETs the database identified by m and fills the computed fields. The
// single-resource read stays server-scoped (per the resource's links.self).
func (r *databaseResource) readInto(ctx context.Context, m *databaseResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a databaseAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "databases", "database-schemas"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
