package provider

import (
	"context"
	"fmt"
	"strings"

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

var (
	_ resource.ResourceWithConfigure      = (*siteIntegrationResource)(nil)
	_ resource.ResourceWithImportState    = (*siteIntegrationResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteIntegrationResource)(nil)
)

type siteIntegrationResource struct {
	siteIntegration
	client *client.Client
}

func (r *siteIntegrationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + r.typeSuffix()
}

func (r *siteIntegrationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	desc := "Enables " + r.label + " for one Laravel Forge site. Import with `organization/server_id/site_id`. Changing an input replaces the integration. "
	attrs := map[string]schema.Attribute{
		"organization": schema.StringAttribute{
			Validators:          segmentValidators(),
			MarkdownDescription: "Organization slug.",
			Required:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"server_id": schema.Int64Attribute{
			Validators:          positiveIDValidators(),
			MarkdownDescription: "Numeric ID of the server hosting the site.",
			Required:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		},
		"site_id": schema.Int64Attribute{
			Validators:          positiveIDValidators(),
			MarkdownDescription: "Numeric ID of the site.",
			Required:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		},
		"id":             schema.StringAttribute{MarkdownDescription: "JSON:API identifier for the integration status.", Computed: true},
		"enabled":        schema.StringAttribute{MarkdownDescription: "Enablement flag reported by Forge as a string.", Computed: true},
		r.installedKey(): schema.BoolAttribute{MarkdownDescription: "Whether Forge detected the required package on the site.", Computed: true},
	}
	if r.slug == "inertia" {
		desc += "Forge has no DELETE endpoint for Inertia SSR. Destroy removes the resource from state and leaves Inertia enabled."
	} else {
		desc += "Destroy disables this integration."
	}
	if r.slug == "laravel-scheduler" || r.slug == "laravel-maintenance" {
		attrs["enabled"] = schema.BoolAttribute{MarkdownDescription: "Whether the integration is enabled.", Computed: true}
	} else {
		attrs["background_process_id"] = schema.Int64Attribute{
			MarkdownDescription: "ID of the background process managed by Forge, if linked. Avoid managing that process independently.",
			Computed:            true,
		}
	}
	switch r.slug {
	case "laravel-scheduler":
		attrs["laravel_installed"] = schema.StringAttribute{MarkdownDescription: "Whether Laravel is installed. Exposed as a string for compatibility.", Computed: true}
		attrs["scheduled_job_id"] = schema.Int64Attribute{
			MarkdownDescription: "ID of the scheduled job managed by Forge, if linked. Avoid managing that job independently.",
			Computed:            true,
		}
	case "laravel-maintenance":
		desc += siteMaintenanceSchema(attrs)
	case "octane":
		desc += siteOctaneSchema(attrs)
	case "reverb":
		siteReverbSchema(attrs)
	}
	resp.Schema = schema.Schema{MarkdownDescription: desc, Attributes: attrs}
}

func (r *siteIntegrationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected resource client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

// Only the three configurable integrations have a request body. In particular,
// Horizon, Inertia, Pulse and Laravel Scheduler expect a bodyless POST.
func (r *siteIntegrationResource) body(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) any {
	switch r.slug {
	case "laravel-maintenance":
		return siteMaintenanceBody(ctx, input, diags)
	case "octane":
		return siteOctaneBody(ctx, input, diags)
	case "reverb":
		return siteReverbBody(ctx, input, diags)
	default:
		return nil
	}
}

func (r *siteIntegrationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	r.body(ctx, req.Config, &resp.Diagnostics)
}

func (r *siteIntegrationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	endpoint := r.endpoint(ctx, req.Plan, &resp.Diagnostics)
	// Write-only arguments are available in configuration only. Keep the plan
	// as the baseline for state, never the configuration that contains secrets.
	body := r.body(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if _, err := r.client.Write(ctx, "POST", endpoint, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to enable "+r.label, err.Error())
		return
	}
	var status siteIntegrationStatus
	err := r.client.WaitFor(ctx, func() (bool, error) {
		var err error
		status, err = r.read(ctx, r.client, endpoint)
		if client.NotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		return status.Enabled.enabled() && !status.transitioning(), nil
	})
	resp.State.Raw = req.Plan.Raw
	if err != nil {
		// Preserve the site's identity after a successful POST. Every computed
		// value must be known or null, even when confirmation failed.
		for name, attribute := range resp.State.Schema.GetAttributes() {
			if attribute.IsComputed() {
				resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), nil)...)
			}
		}
		resp.Diagnostics.AddError("Unable to confirm "+r.label+" was enabled", err.Error())
		return
	}
	resp.Diagnostics.Append(r.setStatus(ctx, &resp.State, status, true)...)
}

func (r *siteIntegrationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	endpoint := r.endpoint(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	status, err := r.read(ctx, r.client, endpoint)
	if client.NotFound(err) || (err == nil && !status.Enabled.enabled() && !status.transitioning()) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read "+r.label, err.Error())
		return
	}
	resp.State = req.State
	resp.Diagnostics.Append(r.setStatus(ctx, &resp.State, status, true)...)
}

func (r *siteIntegrationResource) Update(_ context.Context, _ resource.UpdateRequest, resp *resource.UpdateResponse) {
	resp.Diagnostics.AddError("Integration requires replacement", "Forge has no in-place update endpoint for "+r.label+".")
}

func (r *siteIntegrationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	if r.slug == "inertia" {
		resp.Diagnostics.AddWarning("Inertia SSR remains enabled", "Forge has no disable endpoint for Inertia SSR. The resource was removed from state only.")
		return
	}
	endpoint := r.endpoint(ctx, req.State, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.client.Delete(ctx, endpoint)
	if client.NotFound(err) {
		return
	}
	if err == nil {
		// DELETE is asynchronous. Status endpoints usually keep returning 200
		// with enabled=false, unlike job and process item endpoints.
		err = r.client.WaitFor(ctx, func() (bool, error) {
			status, err := r.read(ctx, r.client, endpoint)
			if client.NotFound(err) {
				return true, nil
			}
			if err != nil {
				return false, err
			}
			return !status.Enabled.enabled() && !status.transitioning(), nil
		})
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to disable "+r.label, err.Error())
	}
}

func (r *siteIntegrationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	var key string
	var value any
	if len(parts) == 4 {
		switch r.slug {
		case "octane":
			if !validSiteOctaneServer(parts[3]) {
				resp.Diagnostics.AddError("Invalid Octane server", "Append swoole, roadrunner or frankenphp to the import ID.")
				return
			}
			key, value = "server", types.StringValue(parts[3])
		case "laravel-maintenance":
			code, err := orgNumericID(parts[3])
			if err != nil || !validSiteMaintenanceStatus(code) {
				resp.Diagnostics.AddError("Invalid maintenance status code", "Append 304, 307, 410 or 503 to the import ID.")
				return
			}
			key, value = "status_code", types.Int64Value(code)
		default:
			resp.Diagnostics.AddError("Invalid import ID", "Expected organization/server_id/site_id.")
			return
		}
		req.ID = strings.Join(parts[:3], "/")
	}
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
	if key != "" && !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(key), value)...)
	}
}
