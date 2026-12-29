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

// --- Singleton-resource pattern. The deployment script has no own id and no
// create/destroy endpoint: it's a single object hanging off a site, edited via
// GET (show) + PUT (update). Identity is the parent ids only; create == update
// (PUT), and remove is a no-op (Forge keeps the script — there's no destroy). ---

var (
	_ resource.Resource                = (*siteDeployScriptResource)(nil)
	_ resource.ResourceWithConfigure   = (*siteDeployScriptResource)(nil)
	_ resource.ResourceWithImportState = (*siteDeployScriptResource)(nil)
)

// NewSiteDeployScriptResource returns a new laravelforge_site_deploy_script resource.
func NewSiteDeployScriptResource() resource.Resource {
	return &siteDeployScriptResource{}
}

type siteDeployScriptResource struct {
	client *client.Client
}

// siteDeployScriptAttributes mirrors the JSON:API "attributes" of a deployment
// script (read shape).
type siteDeployScriptAttributes struct {
	Content    *string `json:"content"`
	AutoSource *bool   `json:"auto_source"`
}

type siteDeployScriptResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	Content      types.String `tfsdk:"content"`
	AutoSource   types.Bool   `tfsdk:"auto_source"`
}

func (r *siteDeployScriptResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_deploy_script"
}

func (r *siteDeployScriptResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the deployment script of a Laravel Forge site. " +
			"The script is a singleton on the site (no separate ID): it is read via " +
			"`GET` and replaced via `PUT`, and removing the resource leaves the script " +
			"in place (Forge has no destroy endpoint for it).",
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
				MarkdownDescription: "ID of the site whose deployment script is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"content": schema.StringAttribute{Sensitive: true,
				MarkdownDescription: "The content of the deployment script.",
				Required:            true,
			},
			"auto_source": schema.BoolAttribute{
				MarkdownDescription: "Make `.env` variables available to the deployment script.",
				Optional:            true,
				Computed:            true,
			},
		},
	}
}

func (r *siteDeployScriptResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// scriptPath is the singleton path for the site's deployment script.
func (r *siteDeployScriptResource) scriptPath(m *siteDeployScriptResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/deployments/script"
}

// write PUTs the planned script and refreshes computed fields from the response.
func (r *siteDeployScriptResource) write(ctx context.Context, m, prior *siteDeployScriptResourceModel) error {
	if !configured(m.Content) {
		return fmt.Errorf("a known deployment script is required before writing")
	}
	body := map[string]any{"content": m.Content.ValueString()}
	setSource := configured(m.AutoSource)
	if prior != nil {
		// Forge requires the whole script even for an auto_source change.
		// Never replay an older file or overwrite an intervening edit.
		var current siteDeployScriptAttributes
		if _, err := r.client.Get(ctx, r.scriptPath(m), &current); err != nil {
			return err
		}
		matches := func(value types.String) bool {
			if current.Content == nil {
				return value.IsNull()
			}
			return configured(value) && sameFileContents(value.ValueString(), *current.Content)
		}
		source := types.BoolPointerValue(current.AutoSource)
		if !matches(prior.Content) && !matches(m.Content) || source.IsNull() ||
			setSource && !source.Equal(prior.AutoSource) && !source.Equal(m.AutoSource) {
			return fmt.Errorf("the deployment script or auto_source changed after planning or could not be verified. Refresh and review a new plan")
		}
		setSource = setSource && !source.Equal(m.AutoSource)
		if matches(m.Content) {
			if !setSource {
				m.AutoSource = source
				return nil
			}
			body["content"] = *current.Content
		}
	}
	if setSource {
		body["auto_source"] = m.AutoSource.ValueBool()
	}

	var a siteDeployScriptAttributes
	if _, err := r.client.Write(ctx, "PUT", r.scriptPath(m), body, &a); err != nil {
		return err
	}
	// A nullable script in the synchronous response is not a replacement
	// for the value just written. A later GET independently detects removal.
	if a.Content != nil && !sameFileContents(m.Content.ValueString(), *a.Content) {
		return fmt.Errorf("the Forge API returned different deployment script contents after the update")
	}
	if a.AutoSource == nil || (configured(m.AutoSource) && m.AutoSource.ValueBool() != *a.AutoSource) {
		return fmt.Errorf("the Forge API did not confirm the requested auto_source setting")
	}
	m.AutoSource = types.BoolValue(*a.AutoSource)
	return nil
}

func (r *siteDeployScriptResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteDeployScriptResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan, nil); err != nil {
		resp.Diagnostics.AddError("Unable to set Forge deployment script", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteDeployScriptResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteDeployScriptResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var a siteDeployScriptAttributes
	if _, err := r.client.Get(ctx, r.scriptPath(&state), &a); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge deployment script", err.Error())
		return
	}
	if a.Content == nil || !configured(state.Content) || !sameFileContents(state.Content.ValueString(), *a.Content) {
		state.Content = types.StringPointerValue(a.Content)
	}
	state.AutoSource = types.BoolPointerValue(a.AutoSource)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteDeployScriptResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteDeployScriptResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	validateSiteItemScope(&resp.Diagnostics, plan.Organization, plan.ServerID, plan.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Organization.IsUnknown() || plan.ServerID.IsUnknown() || plan.SiteID.IsUnknown() ||
		!plan.Organization.Equal(prior.Organization) || !plan.ServerID.Equal(prior.ServerID) || !plan.SiteID.Equal(prior.SiteID) {
		resp.Diagnostics.AddError("Unexpected deployment script scope", "Refresh and review the organization, server and site before updating.")
		return
	}
	if plan.AutoSource.IsUnknown() {
		// Omitted computed settings are learned from Forge.
		var source types.Bool
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("auto_source"), &source)...)
		if resp.Diagnostics.HasError() || !source.IsNull() {
			resp.Diagnostics.AddError("Incomplete deployment script", "Resolve auto_source before updating the script.")
			return
		}
	}
	if err := r.write(ctx, &plan, &prior); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge deployment script", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: the deployment script is a singleton with no destroy
// endpoint, so removing the resource just drops it from state and leaves the
// current script untouched on Forge.
func (r *siteDeployScriptResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id/site_id".
func (r *siteDeployScriptResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
