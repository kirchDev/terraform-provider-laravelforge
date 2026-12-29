package provider

import (
	"context"
	"errors"
	"fmt"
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
	_ resource.Resource                = (*serverPHPFpmConfigResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverPHPFpmConfigResource)(nil)
	_ resource.ResourceWithImportState = (*serverPHPFpmConfigResource)(nil)
)

// NewServerPHPFpmConfigResource returns a new laravelforge_server_php_fpm_config resource.
func NewServerPHPFpmConfigResource() resource.Resource {
	return &serverPHPFpmConfigResource{}
}

type serverPHPFpmConfigResource struct {
	client *client.Client
}

type serverPHPFpmConfigResourceModel struct {
	Organization  types.String `tfsdk:"organization"`
	ServerID      types.Int64  `tfsdk:"server_id"`
	PHPVersion    types.String `tfsdk:"php_version"`
	Configuration types.String `tfsdk:"configuration"`
}

func (r *serverPHPFpmConfigResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_php_fpm_config"
}

func (r *serverPHPFpmConfigResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages PHP-FPM configuration for an installed PHP release. Import as `organization/server_id/php_version`. Removing this resource leaves the file in place.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server the PHP version belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"php_version": schema.StringAttribute{
				MarkdownDescription: "Installation ID as a string. A Forge key such as `php86` or dotted release such as `8.6` is also accepted when it identifies a single installation.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"configuration": schema.StringAttribute{
				Sensitive:           true,
				MarkdownDescription: "The php-fpm configuration content.",
				Required:            true,
			},
		},
	}
}

func (r *serverPHPFpmConfigResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *serverPHPFpmConfigResource) write(ctx context.Context, m *serverPHPFpmConfigResourceModel) error {
	endpoint, err := serverPHPFPMPath(ctx, r.client, m.Organization.ValueString(), m.ServerID.ValueInt64(), m.PHPVersion.ValueString())
	if err != nil {
		return err
	}
	_, err = writeServerPHPConfiguration(ctx, r.client, endpoint, m.Configuration, types.StringNull())
	return err
}

func (r *serverPHPFpmConfigResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverPHPFpmConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge php-fpm configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverPHPFpmConfigResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverPHPFpmConfigResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	endpoint, err := serverPHPFPMPath(ctx, r.client, state.Organization.ValueString(), state.ServerID.ValueInt64(), state.PHPVersion.ValueString())
	var actual types.String
	if err == nil {
		actual, err = readServerPHPConfiguration(ctx, r.client, endpoint, types.StringNull())
	}
	if err != nil {
		if client.NotFound(err) || errors.Is(err, errMissingPHPVersion) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge php-fpm configuration", err.Error())
		return
	}
	state.Configuration = serverPHPConfigurationState(state.Configuration, actual)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverPHPFpmConfigResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serverPHPFpmConfigResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge php-fpm configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: the php-fpm configuration is a singleton with no destroy
// endpoint, so removing the resource just drops it from state and leaves the
// current configuration untouched on Forge.
func (r *serverPHPFpmConfigResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id/php_version".
func (r *serverPHPFpmConfigResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	if len(parts) != 3 || !validOrgSegment(parts[0]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"organization/server_id/php_version\".")
		return
	}
	serverID, err := orgNumericID(parts[1])
	if err != nil || serverID < 1 || (installedPHPID(parts[2]).IsNull() && !validServerPHPKey(serverPHPKey(parts[2]))) {
		resp.Diagnostics.AddError("Invalid import ID", "Provide a positive server ID and a PHP installation ID or valid release.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), serverID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("php_version"), parts[2])...)
}
