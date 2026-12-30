package provider

import (
	"context"
	"fmt"
	"net/url"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*databasePasswordResource)(nil)
	_ resource.ResourceWithImportState    = (*databasePasswordResource)(nil)
	_ resource.ResourceWithValidateConfig = (*databasePasswordResource)(nil)
)

// NewDatabasePasswordResource synchronizes the password kept by Forge.
func NewDatabasePasswordResource() resource.Resource { return &databasePasswordResource{} }

type databasePasswordResource struct {
	client *client.Client
}

type databasePasswordModel struct {
	Organization      types.String `tfsdk:"organization"`
	ServerID          types.Int64  `tfsdk:"server_id"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
}

func (r *databasePasswordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_database_password"
}

func (r *databasePasswordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Synchronizes the database password stored by Forge after the password has already changed on the server. " +
			"This does not change any database account on the server. Forge provides no read or delete endpoint for this value. " +
			"Refresh cannot detect external changes. Destroy only stops management. Import an existing revision as `organization/server_id/password_wo_version`.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server whose database connection Forge manages.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"password_wo": schema.StringAttribute{
				MarkdownDescription: "Current database password, up to 255 characters. This write-only value is omitted from plan and state. Requires OpenTofu or Terraform 1.11 or later.",
				Required:            true, Sensitive: true, WriteOnly: true,
			},
			"password_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision number. Increment it whenever the password should be sent to Forge again.",
				Required:            true,
			},
		},
	}
}

func (r *databasePasswordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *databasePasswordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config databasePasswordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		validateDatabasePassword(types.StringNull(), config.PasswordWO, config.PasswordWOVersion, true, true, &resp.Diagnostics)
	}
}

// Read the secret from configuration only. The planned value must remain null.
func (r *databasePasswordResource) write(ctx context.Context, config tfsdk.Config, plan tfsdk.Plan, state *tfsdk.State, diags *diag.Diagnostics) {
	var m databasePasswordModel
	var password types.String
	diags.Append(plan.Get(ctx, &m)...)
	diags.Append(config.GetAttribute(ctx, path.Root("password_wo"), &password)...)
	if diags.HasError() {
		return
	}
	validateDatabasePassword(types.StringNull(), password, m.PasswordWOVersion, true, true, diags)
	if diags.HasError() {
		return
	}
	if password.IsUnknown() || m.PasswordWOVersion.IsUnknown() {
		diags.AddError("Unknown password or revision", "Provide a known password_wo and password_wo_version before applying.")
		return
	}
	endpoint := fmt.Sprintf("/api/orgs/%s/servers/%d/database/password", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
	if _, err := r.client.Write(ctx, "PUT", endpoint, map[string]string{"password": password.ValueString()}, nil); err != nil {
		diags.AddError("Unable to synchronize Forge database password", err.Error())
		return
	}
	m.PasswordWO = types.StringNull()
	diags.Append(state.Set(ctx, &m)...)
}

func (r *databasePasswordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.write(ctx, req.Config, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *databasePasswordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior, desired types.Int64
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("password_wo_version"), &prior)...)
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("password_wo_version"), &desired)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if desired.Equal(prior) {
		resp.State = req.State
		return
	}
	r.write(ctx, req.Config, req.Plan, &resp.State, &resp.Diagnostics)
}

func (r *databasePasswordResource) Read(_ context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	resp.State = req.State
}

func (r *databasePasswordResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {
}

func (r *databasePasswordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "password_wo_version")
}

// A schema can take a password only at creation. The other database resources
// use the separate revision to rotate a write-only password without storing it.
func validateDatabasePassword(password, wo types.String, revision types.Int64, required, versioned bool, diags *diag.Diagnostics) {
	if !password.IsNull() && !wo.IsNull() {
		diags.AddError("Conflicting database passwords", "Configure either password or password_wo.")
	}
	if required && password.IsNull() && wo.IsNull() {
		diags.AddError("Missing database password", "Provide a password when creating a database user or synchronizing a database password.")
	}
	if versioned && (wo.IsNull() != revision.IsNull() || (!revision.IsNull() && !revision.IsUnknown() && revision.ValueInt64() <= 0)) {
		diags.AddAttributeError(path.Root("password_wo_version"), "Invalid password revision", "Configure password_wo and a positive password_wo_version together.")
	}
	for _, value := range []types.String{password, wo} {
		if !value.IsNull() && !value.IsUnknown() && (value.ValueString() == "" || utf8.RuneCountInString(value.ValueString()) > 255) {
			diags.AddError("Invalid database password length", "A database password must contain between 1 and 255 characters.")
		}
	}
}
