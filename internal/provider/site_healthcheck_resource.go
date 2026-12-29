package provider

import (
	"context"
	"fmt"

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
	_ resource.Resource                = (*siteHealthcheckResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*siteHealthcheckResource)(nil)
	_ resource.ResourceWithConfigure   = (*siteHealthcheckResource)(nil)
	_ resource.ResourceWithImportState = (*siteHealthcheckResource)(nil)
)

// NewSiteHealthcheckResource returns a new laravelforge_site_healthcheck resource.
func NewSiteHealthcheckResource() resource.Resource {
	return &siteHealthcheckResource{}
}

type siteHealthcheckResource struct {
	client *client.Client
}

// siteHealthcheckAttributes mirrors the JSON:API "attributes" of the
// healthcheck endpoint resource (read shape).
type siteHealthcheckAttributes struct {
	HealthcheckEndpoint *string `json:"healthcheck_endpoint"`
}

type siteHealthcheckResourceModel struct {
	Organization        types.String `tfsdk:"organization"`
	ServerID            types.Int64  `tfsdk:"server_id"`
	SiteID              types.Int64  `tfsdk:"site_id"`
	HealthcheckEndpoint types.String `tfsdk:"healthcheck_endpoint"`
	ClearOnDestroy      types.Bool   `tfsdk:"clear_on_destroy"`
}

func (r *siteHealthcheckResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_healthcheck"
}

func (r *siteHealthcheckResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the healthcheck endpoint for one site. Omit the endpoint to keep its current value. Import with `organization/server_id/site_id`.",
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
				MarkdownDescription: "ID of the site whose healthcheck endpoint is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"clear_on_destroy": schema.BoolAttribute{
				MarkdownDescription: "Clear the endpoint on destroy. Defaults to true for an explicitly configured endpoint and false when omitted or imported.",
				Optional:            true, Computed: true,
			},
			"healthcheck_endpoint": schema.StringAttribute{Sensitive: true,
				MarkdownDescription: "The endpoint / URL used to perform healthchecks (e.g. `https://my-app.com/up`).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *siteHealthcheckResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config siteHealthcheckResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() && config.ClearOnDestroy.IsNull() && !config.HealthcheckEndpoint.IsUnknown() {
		resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("clear_on_destroy"), !config.HealthcheckEndpoint.IsNull())...)
	}
}

func (r *siteHealthcheckResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteHealthcheckResource) healthcheckPath(m *siteHealthcheckResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/healthcheck"
}

// write PUTs the (flat) healthcheck endpoint body. The PUT returns 204 No
// Content, so the caller reads back to populate computed state.
func (r *siteHealthcheckResource) write(ctx context.Context, m *siteHealthcheckResourceModel) error {
	body := map[string]any{}
	if m.HealthcheckEndpoint.IsNull() || m.HealthcheckEndpoint.IsUnknown() {
		body["healthcheck_endpoint"] = nil
	} else {
		body["healthcheck_endpoint"] = m.HealthcheckEndpoint.ValueString()
	}
	_, err := r.client.Write(ctx, "PUT", r.healthcheckPath(m), body, nil)
	return err
}

func (r *siteHealthcheckResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteHealthcheckResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var endpoint types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("healthcheck_endpoint"), &endpoint)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(endpoint) {
		if err := r.write(ctx, &plan); err != nil {
			resp.Diagnostics.AddError("Unable to set Forge site healthcheck endpoint", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read healthcheck endpoint after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteHealthcheckResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteHealthcheckResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if state.ClearOnDestroy.IsNull() {
		// Preserve the original destroy behavior for existing resources.
		state.ClearOnDestroy = types.BoolValue(true)
	}
	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge site healthcheck endpoint", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteHealthcheckResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan siteHealthcheckResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var endpoint types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("healthcheck_endpoint"), &endpoint)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(endpoint) {
		if err := r.write(ctx, &plan); err != nil {
			resp.Diagnostics.AddError("Unable to update Forge site healthcheck endpoint", err.Error())
			return
		}
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read healthcheck endpoint after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete clears the healthcheck endpoint (no DELETE endpoint exists): PUT a
// null endpoint so the site no longer has one configured.
func (r *siteHealthcheckResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteHealthcheckResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(state.ClearOnDestroy) && !state.ClearOnDestroy.ValueBool() {
		return
	}
	state.HealthcheckEndpoint = types.StringNull()
	if err := r.write(ctx, &state); err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Unable to clear Forge site healthcheck endpoint", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id".
func (r *siteHealthcheckResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("clear_on_destroy"), false)...)
	}
}

// readInto GETs the site's healthcheck endpoint and fills the model.
func (r *siteHealthcheckResource) readInto(ctx context.Context, m *siteHealthcheckResourceModel) error {
	var a siteHealthcheckAttributes
	if _, err := r.client.Get(ctx, r.healthcheckPath(m), &a); err != nil {
		return err
	}
	m.HealthcheckEndpoint = types.StringPointerValue(a.HealthcheckEndpoint)
	return nil
}
