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

// --- Singleton resource: default site/FPM PHP version for a Laravel Forge
// server. Identity is the parent ids only (organization + server_id); GET show
// + PUT update only, so create == PUT and there is no destroy. ---

var (
	_ resource.ResourceWithValidateConfig = (*serverPHPSiteVersionResource)(nil)
	_ resource.Resource                   = (*serverPHPSiteVersionResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverPHPSiteVersionResource)(nil)
	_ resource.ResourceWithImportState    = (*serverPHPSiteVersionResource)(nil)
)

// NewServerPhpSiteVersionResource returns a new laravelforge_server_php_site_version resource.
func NewServerPhpSiteVersionResource() resource.Resource {
	return &serverPHPSiteVersionResource{}
}

type serverPHPSiteVersionResource struct {
	client *client.Client
}

// serverPHPSiteVersionAttributes mirrors the JSON:API "attributes" of the
// PhpVersionResource (read shape).
type serverPHPSiteVersionAttributes = serverPHPVersionAttributes

type serverPHPSiteVersionModel struct {
	Organization   types.String `tfsdk:"organization"`
	ServerID       types.Int64  `tfsdk:"server_id"`
	PHPVersion     types.String `tfsdk:"php_version"`
	Version        types.String `tfsdk:"version"`
	BinaryName     types.String `tfsdk:"binary_name"`
	PatchVersion   types.String `tfsdk:"patch_version"`
	PackageVersion types.String `tfsdk:"package_version"`
	PHPVersionID   types.Int64  `tfsdk:"php_version_id"`
	Status         types.String `tfsdk:"status"`
	CreatedAt      types.String `tfsdk:"created_at"`
	UpdatedAt      types.String `tfsdk:"updated_at"`
}

func (r *serverPHPSiteVersionResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_php_site_version"
}

func (r *serverPHPSiteVersionResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the default site/FPM PHP version for a Laravel Forge server. Import using `organization/server_id`. Removing the resource leaves the server default unchanged.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server whose default site PHP version is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"php_version": schema.StringAttribute{
				MarkdownDescription: "Default PHP version from `5.6`, `7.0` to `7.4` or `8.0` to `8.6`. An installation key such as `php86` is also accepted.",
				Required:            true,
			},
			"version": schema.StringAttribute{
				MarkdownDescription: "PHP version as reported by Forge.",
				Computed:            true,
			},
			"php_version_id":  schema.Int64Attribute{MarkdownDescription: "ID of the active PHP installation.", Computed: true},
			"patch_version":   schema.StringAttribute{MarkdownDescription: "Installed patch release reported by the PHP binary, when available.", Computed: true},
			"package_version": schema.StringAttribute{MarkdownDescription: "Installed Debian package version including the package revision, when available.", Computed: true},
			"binary_name":     schema.StringAttribute{MarkdownDescription: "PHP binary name (e.g. `php8.6`).", Computed: true},
			"status":          schema.StringAttribute{MarkdownDescription: "PHP version status.", Computed: true},
			"created_at":      schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":      schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *serverPHPSiteVersionResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateServerPHPVersion(ctx, req, resp, "php_version")
}

func (r *serverPHPSiteVersionResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *serverPHPSiteVersionResource) singletonPath(m *serverPHPSiteVersionModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/php/site-version",
		url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

// write PUTs the desired PHP version and reads the resulting state back in.
func (r *serverPHPSiteVersionResource) write(ctx context.Context, m *serverPHPSiteVersionModel) error {
	if err := setServerPHPDefault(ctx, r.client, r.singletonPath(m), m.PHPVersion.ValueString()); err != nil {
		return err
	}
	want := m.PHPVersion
	return r.client.WaitFor(ctx, func() (bool, error) {
		m.PHPVersion = want
		err := r.readInto(ctx, m)
		return m.PHPVersion.Equal(want), err
	})
}

func (r *serverPHPSiteVersionResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan serverPHPSiteVersionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge default site PHP version", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverPHPSiteVersionResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverPHPSiteVersionModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge default site PHP version", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *serverPHPSiteVersionResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan serverPHPSiteVersionModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge default site PHP version", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: the default site PHP version is a singleton with no
// destroy endpoint.
func (r *serverPHPSiteVersionResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id".
func (r *serverPHPSiteVersionResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id")
}

// readInto GETs the singleton default site PHP version and fills the computed
// fields. The reported "version" is mirrored into php_version so plan and state
// converge.
func (r *serverPHPSiteVersionResource) readInto(ctx context.Context, m *serverPHPSiteVersionModel) error {
	var a serverPHPSiteVersionAttributes
	id, err := r.client.Get(ctx, r.singletonPath(m), &a)
	if err != nil {
		return err
	}
	m.PHPVersionID = installedPHPID(id)
	m.Version = types.StringValue(a.Version)
	if serverPHPDisplay(m.PHPVersion.ValueString()) != serverPHPDisplay(a.Version) || m.PHPVersion.IsNull() {
		m.PHPVersion = types.StringValue(serverPHPDisplay(a.Version))
	}
	m.BinaryName = types.StringValue(a.BinaryName)
	m.PatchVersion = types.StringPointerValue(a.PatchVersion)
	m.PackageVersion = types.StringPointerValue(a.PackageVersion)
	m.Status = types.StringValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
