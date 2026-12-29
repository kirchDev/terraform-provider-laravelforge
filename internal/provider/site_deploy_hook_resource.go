package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                   = (*siteDeployHookResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteDeployHookResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteDeployHookResource)(nil)
	_ resource.ResourceWithImportState    = (*siteDeployHookResource)(nil)
)

// NewSiteDeployHookResource returns a new laravelforge_site_deploy_hook resource.
func NewSiteDeployHookResource() resource.Resource {
	return &siteDeployHookResource{}
}

type siteDeployHookResource struct {
	client *client.Client
}

// siteDeployHookAttributes mirrors the JSON:API "attributes" of the
// DeployHookResource. Defined once and reused by the data source.
type siteDeployHookAttributes struct {
	URL string `json:"url"`
}

type siteDeployHookResourceModel struct {
	Organization    types.String `tfsdk:"organization"`
	ServerID        types.Int64  `tfsdk:"server_id"`
	SiteID          types.Int64  `tfsdk:"site_id"`
	URL             types.String `tfsdk:"url"`
	RotationVersion types.Int64  `tfsdk:"rotation_version"`
}

func (r *siteDeployHookResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_deploy_hook"
}

func (r *siteDeployHookResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the existing deployment hook by default. To invalidate the old URL and rotate its token, explicitly set or change rotation_version. Destroy only removes management. Protect access to the state file.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server the site belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the site whose deploy hook is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"rotation_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Setting or changing this positive revision explicitly regenerates the deployment URL. Omit to keep the current token."},
			"url": schema.StringAttribute{Sensitive: true,
				MarkdownDescription: "The deployment-trigger URL for the site.",
				Computed:            true,
			},
		},
	}
}

func (r *siteDeployHookResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config siteDeployHookResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if configured(config.RotationVersion) && config.RotationVersion.ValueInt64() < 1 {
		resp.Diagnostics.AddError("Invalid deployment hook revision", "Set rotation_version to a positive integer or omit it to keep the current URL.")
	}
}

func (r *siteDeployHookResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteDeployHookResource) hookPath(m *siteDeployHookResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/deployments/deploy-hook"
}

func (r *siteDeployHookResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteDeployHookResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.applyHook(ctx, &plan, configured(plan.RotationVersion)); err != nil {
		resp.Diagnostics.AddError("Unable to manage site deployment hook", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteDeployHookResource) applyHook(ctx context.Context, m *siteDeployHookResourceModel, rotate bool) error {
	var a siteDeployHookAttributes
	var err error
	if rotate {
		_, err = r.client.Write(ctx, "PUT", r.hookPath(m), nil, &a)
	} else {
		_, err = r.client.Get(ctx, r.hookPath(m), &a)
	}
	if err != nil {
		return err
	}
	if a.URL == "" {
		return fmt.Errorf("deployment hook missing from Forge response")
	}
	m.URL = types.StringValue(a.URL)
	return nil
}

func (r *siteDeployHookResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteDeployHookResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.applyHook(ctx, &state, false); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge site deploy hook", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteDeployHookResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteDeployHookResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.applyHook(ctx, &plan, configured(plan.RotationVersion) && !plan.RotationVersion.Equal(prior.RotationVersion)); err != nil {
		resp.Diagnostics.AddError("Unable to update site deployment hook", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: Forge exposes no endpoint to remove the deploy hook, so
// the resource is simply dropped from state.
func (r *siteDeployHookResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id/site_id".
func (r *siteDeployHookResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
