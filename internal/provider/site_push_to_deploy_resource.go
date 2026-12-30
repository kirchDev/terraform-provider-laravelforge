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
	_ resource.Resource                = (*sitePushToDeployResource)(nil)
	_ resource.ResourceWithConfigure   = (*sitePushToDeployResource)(nil)
	_ resource.ResourceWithImportState = (*sitePushToDeployResource)(nil)
)

// NewSitePushToDeployResource returns a new laravelforge_site_push_to_deploy resource.
func NewSitePushToDeployResource() resource.Resource {
	return &sitePushToDeployResource{}
}

type sitePushToDeployResource struct {
	client *client.Client
}

type sitePushToDeployResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
}

func (r *sitePushToDeployResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_push_to_deploy"
}

func (r *sitePushToDeployResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Enables push-to-deploy and reads the site's quick_deploy setting to detect drift. Destroy disables push-to-deploy. For new sites you may instead set push_to_deploy directly on the site. Manage this setting in one place.",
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
				MarkdownDescription: "ID of the site to enable push-to-deploy on.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
		},
	}
}

func (r *sitePushToDeployResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// path returns the push-to-deploy singleton endpoint for the site in m.
func (r *sitePushToDeployResource) path(m *sitePushToDeployResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/deployments/push-to-deploy"
}

func (r *sitePushToDeployResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sitePushToDeployResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	enabled, err := r.enabled(ctx, &plan)
	if err == nil && !enabled {
		_, err = r.client.Write(ctx, "POST", r.path(&plan), nil, nil)
		if err == nil {
			err = r.wait(ctx, &plan, true)
		}
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to enable push-to-deploy", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sitePushToDeployResource) enabled(ctx context.Context, m *sitePushToDeployResourceModel) (bool, error) {
	a, _, _, err := readSite(ctx, r.client, m.Organization, m.ServerID, m.SiteID, false)
	if err != nil {
		return false, err
	}
	if a.QuickDeploy == nil {
		return false, fmt.Errorf("missing quick_deploy attribute in Forge site response")
	}
	return *a.QuickDeploy, nil
}

func (r *sitePushToDeployResource) wait(ctx context.Context, m *sitePushToDeployResourceModel, value bool) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		enabled, err := r.enabled(ctx, m)
		if !value && client.NotFound(err) {
			return true, nil
		}
		return enabled == value, err
	})
}

func (r *sitePushToDeployResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sitePushToDeployResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	enabled, err := r.enabled(ctx, &state)
	if client.NotFound(err) || err == nil && !enabled {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read push-to-deploy", err.Error())
	}
}

// Update can never run: every attribute is RequiresReplace, so a change forces
// destroy+create. It exists only to satisfy the resource.Resource interface.
func (r *sitePushToDeployResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan sitePushToDeployResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sitePushToDeployResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sitePushToDeployResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.Delete(ctx, r.path(&state))
	if client.NotFound(err) {
		return
	}
	if err == nil {
		err = r.wait(ctx, &state, false)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to disable push-to-deploy", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id".
func (r *sitePushToDeployResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
