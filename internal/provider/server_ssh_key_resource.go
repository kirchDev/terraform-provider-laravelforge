package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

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
	_ resource.Resource                = (*serverSSHKeyResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverSSHKeyResource)(nil)
	_ resource.ResourceWithImportState = (*serverSSHKeyResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*serverSSHKeyResource)(nil)
)

// NewServerSSHKeyResource returns a new laravelforge_server_ssh_key resource.
func NewServerSSHKeyResource() resource.Resource {
	return &serverSSHKeyResource{}
}

type serverSSHKeyResource struct {
	client *client.Client
}

// serverSSHKeyAttributes mirrors the JSON:API "attributes" of an SSH key (read
// shape). The public key body ("key") is write-only on create and is never
// returned by reads, so it is absent here.
type serverSSHKeyAttributes struct {
	Name      string `json:"name"`
	User      string `json:"user"`
	Username  string `json:"username"`
	CreatedBy *int64 `json:"created_by"`
	UpdatedAt string `json:"updated_at"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
}

func (a serverSSHKeyAttributes) systemUser() string {
	if a.User != "" {
		return a.User
	}
	return a.Username
}

type serverSSHKeyResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	User         types.String `tfsdk:"user"`
	Username     types.String `tfsdk:"username"`
	PublicKey    types.String `tfsdk:"public_key"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
	CreatedBy    types.Int64  `tfsdk:"created_by"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *serverSSHKeyResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_ssh_key"
}

func (r *serverSSHKeyResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages an SSH key authorized on a Laravel Forge server. The key and system user are immutable. Import as `organization/server_id/id`. Forge does not return the public key. Supplying it for the first time on an imported key records the value locally without reinstalling it.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server to add the SSH key to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the SSH key.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Display name of the SSH key.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "System user for the SSH key. Defaults to `forge` at creation.",
				Optional:            true, Computed: true,
			},
			"username": schema.StringAttribute{
				MarkdownDescription: "Legacy alias of `user`. Both fields expose the same system user.",
				Optional:            true, Computed: true,
				DeprecationMessage: "Use user for the SSH key's system account.",
			},
			"public_key": schema.StringAttribute{
				MarkdownDescription: "Public SSH key required when creating or replacing the key. Forge never returns the public key.",
				Optional:            true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Installation status.", Computed: true},
			"created_by": schema.Int64Attribute{MarkdownDescription: "Forge user ID of the key creator, when available.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Time the key was last updated.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
}

// Both HCL names describe the same immutable field. Moving from username to
// user with the same value must not uninstall an existing key.
func (r *serverSSHKeyResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, state, plan serverSSHKeyResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	creating := req.State.Raw.IsNull()
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.User.IsNull() && !config.Username.IsNull() && !config.User.IsUnknown() && !config.Username.IsUnknown() && !config.User.Equal(config.Username) {
		resp.Diagnostics.AddAttributeError(path.Root("user"), "Conflicting SSH users", "Configure user or username, or use the same value for both.")
		return
	}
	prior := state.User
	if prior.IsNull() {
		prior = state.Username
	}
	desired := config.User
	if desired.IsNull() {
		desired = config.Username
	}
	if desired.IsNull() {
		desired = prior
	}
	if desired.IsNull() {
		desired = types.StringValue("forge")
	}
	if !desired.IsUnknown() && strings.TrimSpace(desired.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("user"), "Missing SSH user", "Choose a system user or omit user to use Forge's default.")
		return
	}
	// Only fill the missing alias. A configured value may still be unknown
	// when its counterpart already has a known value.
	if config.User.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("user"), desired)...)
	}
	if config.Username.IsNull() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("username"), desired)...)
	}
	if !creating {
		if !prior.IsNull() && !prior.Equal(desired) {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("user"))
		}
		if !state.PublicKey.IsNull() && !config.PublicKey.IsNull() && !config.PublicKey.Equal(state.PublicKey) {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("public_key"))
		}
		creating = len(resp.RequiresReplace) > 0 || !plan.Organization.Equal(state.Organization) || !plan.ServerID.Equal(state.ServerID) || !plan.Name.Equal(state.Name)
	}
	if creating && !config.PublicKey.IsUnknown() && strings.TrimSpace(config.PublicKey.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Missing SSH public key", "Provide a public key to create or replace this SSH key.")
	}
}

func (r *serverSSHKeyResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *serverSSHKeyResource) basePath(m *serverSSHKeyResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/ssh-keys", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

func (r *serverSSHKeyResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverSSHKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if plan.PublicKey.IsUnknown() || strings.TrimSpace(plan.PublicKey.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("public_key"), "Missing SSH public key", "Provide a public key before applying.")
		return
	}
	user := plan.User
	if user.IsNull() || user.IsUnknown() {
		user = plan.Username
	}
	if user.IsNull() || user.IsUnknown() {
		user = types.StringValue("forge")
	}
	body := map[string]any{
		"name": plan.Name.ValueString(),
		"user": user.ValueString(),
		"key":  plan.PublicKey.ValueString(),
	}

	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&plan), body, func(item client.RawResource) (bool, error) {
		var a serverSSHKeyAttributes
		if err := item.Decode(&a); err != nil {
			return false, err
		}
		return a.Name == plan.Name.ValueString() && a.systemUser() == user.ValueString(), nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge SSH key", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected SSH key ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read SSH key after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverSSHKeyResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverSSHKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "" && state.User.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge SSH key", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// The API has no update endpoint. Recording a public key after import or
// adopting the new argument name is a local state change.
func (r *serverSSHKeyResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serverSSHKeyResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge SSH key", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverSSHKeyResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverSSHKeyResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge SSH key", err.Error())
	}
}

// ImportState accepts "organization/server_id/id". public_key is not stored by
// Forge, so an imported key has a null public_key until the config supplies one.
func (r *serverSSHKeyResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// readInto GETs the SSH key identified by m and fills the computed fields. The
// single-key read is server-scoped (per the item route, confirmed against the
// live API), unlike sites whose single read is org-level. The public key body
// is never returned, so public_key is left untouched.
func (r *serverSSHKeyResource) readInto(ctx context.Context, m *serverSSHKeyResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a serverSSHKeyAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "keys"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.User = types.StringValue(a.systemUser())
	m.Username = m.User
	m.CreatedBy = types.Int64PointerValue(a.CreatedBy)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	return nil
}
