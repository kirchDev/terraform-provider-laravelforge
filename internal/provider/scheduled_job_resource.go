package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*scheduledJobResource)(nil)
	_ resource.ResourceWithImportState    = (*scheduledJobResource)(nil)
	_ resource.ResourceWithValidateConfig = (*scheduledJobResource)(nil)
)

// NewScheduledJobResource manages a server-scoped scheduled job.
func NewScheduledJobResource() resource.Resource { return &scheduledJobResource{} }

type scheduledJobResource struct {
	client *client.Client
	site   bool
}

type scheduledJobResourceModel struct {
	scheduledJobModel
	Heartbeat   types.Bool  `tfsdk:"heartbeat"`
	GracePeriod types.Int64 `tfsdk:"grace_period"`
}

func (r *scheduledJobResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + scheduledJobSuffix(r.site)
}

func (r *scheduledJobResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"organization": schema.StringAttribute{
			Validators:          segmentValidators(),
			MarkdownDescription: "Organization slug.",
			Required:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"server_id": schema.Int64Attribute{
			Validators:          positiveIDValidators(),
			MarkdownDescription: "Numeric ID of the server running the job.",
			Required:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		},
		"id": schema.Int64Attribute{MarkdownDescription: "Numeric ID of the scheduled job.", Computed: true},
		"command": schema.StringAttribute{
			MarkdownDescription: "Command to run on the server.",
			Required:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"user": schema.StringAttribute{
			MarkdownDescription: "System account that runs the command.",
			Required:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"frequency": schema.StringAttribute{
			MarkdownDescription: "How often to run the job. Choose `minutely`, `hourly`, `nightly`, `weekly`, `monthly`, `reboot` or `custom`.",
			Required:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
		},
		"name": schema.StringAttribute{
			MarkdownDescription: "Optional display name of the job. Forge may choose a name when omitted.",
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()},
		},
		"cron": schema.StringAttribute{
			MarkdownDescription: "Cron expression. Set this only for `custom` schedules. A preset ignores a legacy configured value and generates its own expression.",
			Optional:            true,
			Computed:            true,
			PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIf(customCronChange, "Changing a custom cron expression replaces this job.", "Changing a custom cron expression replaces this job.")},
		},
		"heartbeat": schema.BoolAttribute{
			MarkdownDescription: "Ask Forge to create a heartbeat for this job. Forge accepts this at creation and omits it from job reads.",
			Optional:            true,
			PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
		},
		"grace_period": schema.Int64Attribute{
			MarkdownDescription: "Heartbeat grace period in minutes. Set `heartbeat = true` and choose 1, 2, 5, 10, 30 or 60. Forge omits this value from job reads.",
			Optional:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		},
		"status":        schema.StringAttribute{MarkdownDescription: "Current provisioning status of the job.", Computed: true},
		"next_run_time": schema.StringAttribute{MarkdownDescription: "Time of the next scheduled run, if available.", Computed: true},
		"created_at":    schema.StringAttribute{MarkdownDescription: "Creation timestamp, if available.", Computed: true},
		"updated_at":    schema.StringAttribute{MarkdownDescription: "Last update timestamp, if available.", Computed: true},
	}
	scope, importID := "server", "organization/server_id/scheduled_job_id"
	if r.site {
		attrs["site_id"] = schema.Int64Attribute{Validators: positiveIDValidators(),
			MarkdownDescription: "Numeric ID of the site that owns this job.",
			Required:            true,
			PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
		}
		scope, importID = "site", "organization/server_id/site_id/scheduled_job_id"
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "Manages a scheduled job on a Laravel Forge " + scope + ". Forge has no update endpoint, so changing an effective schedule setting replaces the job. Import with `" + importID + "`. " +
		"If monitoring was configured, append `/true` or `/true/5` (using the original grace period) to retain these creation settings on import. Avoid managing the same job through the Laravel Scheduler integration."}
}

func (r *scheduledJobResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *scheduledJobResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var job siteScheduledJobResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, job.model(r.site))...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !job.Frequency.IsUnknown() && !job.Frequency.IsNull() {
		switch job.Frequency.ValueString() {
		case "custom":
			if !job.Cron.IsUnknown() && strings.TrimSpace(job.Cron.ValueString()) == "" {
				resp.Diagnostics.AddAttributeError(path.Root("cron"), "Missing cron expression", "Set cron when frequency is custom.")
			}
		case "minutely", "hourly", "nightly", "weekly", "monthly", "reboot":
			if !job.Cron.IsNull() && !job.Cron.IsUnknown() {
				resp.Diagnostics.AddAttributeWarning(path.Root("cron"), "Cron expression ignored", "Forge generates the cron expression for preset frequencies. Remove cron or choose custom. A legacy value is retained locally and is never sent with a preset.")
			}
		default:
			resp.Diagnostics.AddAttributeError(path.Root("frequency"), "Invalid frequency", "Choose minutely, hourly, nightly, weekly, monthly, reboot or custom.")
		}
	}
	if !job.GracePeriod.IsNull() && !job.GracePeriod.IsUnknown() {
		if !validHeartbeatGracePeriod(job.GracePeriod.ValueInt64()) {
			resp.Diagnostics.AddAttributeError(path.Root("grace_period"), "Invalid grace period", "Choose 1, 2, 5, 10, 30 or 60 minutes.")
		}
		if !job.Heartbeat.IsUnknown() && !job.Heartbeat.ValueBool() {
			resp.Diagnostics.AddAttributeError(path.Root("grace_period"), "Missing heartbeat", "Set heartbeat to true when configuring a grace period.")
		}
	}
}

func scheduledJobsPath(org types.String, server, site types.Int64) string {
	base := fmt.Sprintf("/api/orgs/%s/servers/%d", url.PathEscape(org.ValueString()), server.ValueInt64())
	if !site.IsNull() {
		base += fmt.Sprintf("/sites/%d", site.ValueInt64())
	}
	return base + "/scheduled-jobs"
}

func (job *siteScheduledJobResourceModel) itemPath() string {
	return fmt.Sprintf("%s/%d", scheduledJobsPath(job.Organization, job.ServerID, job.SiteID), job.ID.ValueInt64())
}

func (r *scheduledJobResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var job siteScheduledJobResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, job.model(r.site))...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := map[string]any{"command": job.Command.ValueString(), "user": job.User.ValueString(), "frequency": job.Frequency.ValueString()}
	if job.Name.IsUnknown() {
		job.Name = types.StringNull()
	}
	if !job.Name.IsNull() {
		body["name"] = job.Name.ValueString()
	}
	if job.Frequency.ValueString() == "custom" {
		body["cron"] = job.Cron.ValueString()
	}
	if !job.Heartbeat.IsNull() {
		body["heartbeat"] = job.Heartbeat.ValueBool()
	}
	if !job.GracePeriod.IsNull() {
		body["grace_period"] = job.GracePeriod.ValueInt64()
	}

	rawID, err := r.client.Write(ctx, "POST", scheduledJobsPath(job.Organization, job.ServerID, job.SiteID), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge scheduled job", err.Error())
		return
	}
	id, err := orgNumericID(rawID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid scheduled job ID", "Forge did not return a positive scheduled job ID. Check the job list before retrying.")
		return
	}
	job.ID = types.Int64Value(id)
	// A 202 includes an ID before the job is necessarily visible. Retain the
	// identity even on a failed refresh so the new job can still be removed.
	job.Status, job.CreatedAt, job.UpdatedAt, job.NextRunTime = types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull()
	if job.Cron.IsUnknown() {
		job.Cron = types.StringNull()
	}
	err = r.client.WaitFor(ctx, func() (bool, error) {
		if err := r.readInto(ctx, &job); err != nil {
			if client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		switch strings.ToLower(job.Status.ValueString()) {
		case "installing", "pending", "creating":
			return false, nil
		case "failed", "error":
			return false, fmt.Errorf("failed to install Forge scheduled job %d", id)
		default:
			return true, nil
		}
	})
	if retainAcceptedCreate(ctx, req, resp, job.ID, job.Status, err, "") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, job.model(r.site))...)
	if err != nil {
		resp.Diagnostics.AddError("Unable to confirm creation of Forge scheduled job", err.Error())
	}
}

func (r *scheduledJobResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var job siteScheduledJobResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, job.model(r.site))...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.readInto(ctx, &job)
	if retainPendingRead(ctx, req, resp, job.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge scheduled job", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, job.model(r.site))...)
}

func (r *scheduledJobResource) readInto(ctx context.Context, job *siteScheduledJobResourceModel) error {
	prior := job.scheduledJobModel
	if err := job.read(ctx, r.client, job.SiteID); err != nil {
		return err
	}
	// Keep the spelling used by old configurations for equivalent values.
	// An unrelated command or a different case-sensitive system user still
	// appears as drift. Data sources always show Forge's representation.
	if !prior.Name.IsNull() && !prior.Name.IsUnknown() && strings.TrimSpace(prior.Name.ValueString()) == strings.TrimSpace(job.Name.ValueString()) {
		job.Name = prior.Name
	}
	if sameServerCommand(prior.Command.ValueString(), job.Command.ValueString()) {
		job.Command = prior.Command
	}
	if strings.TrimSpace(prior.User.ValueString()) == job.User.ValueString() {
		job.User = prior.User
	}
	job.Frequency = types.StringValue(strings.ToLower(job.Frequency.ValueString()))
	if !prior.Cron.IsNull() && !prior.Cron.IsUnknown() && prior.Frequency.Equal(job.Frequency) &&
		(job.Frequency.ValueString() != "custom" || strings.Join(strings.Fields(prior.Cron.ValueString()), " ") == strings.Join(strings.Fields(job.Cron.ValueString()), " ")) {
		job.Cron = prior.Cron
	}
	return nil
}

func customCronChange(ctx context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	var frequency types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("frequency"), &frequency)...)
	resp.RequiresReplace = frequency.ValueString() == "custom" || frequency.IsUnknown()
}

// A legacy preset cron is local metadata. All effective schedule changes
// require replacement because Forge provides no update endpoint.
func (r *scheduledJobResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var state, plan siteScheduledJobResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, state.model(r.site))...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, plan.model(r.site))...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Frequency.ValueString() == "custom" || !plan.Frequency.Equal(state.Frequency) {
		resp.Diagnostics.AddError("Scheduled jobs cannot be updated in place", "Replace the scheduled job to change its settings.")
		return
	}
	state.Cron = plan.Cron
	if state.Cron.IsUnknown() {
		state.Cron = types.StringNull()
	}
	if err := r.readInto(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge scheduled job", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, state.model(r.site))...)
}

func (r *scheduledJobResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var job siteScheduledJobResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, job.model(r.site))...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, job.itemPath()); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge scheduled job", err.Error())
	}
}

func (r *scheduledJobResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	fields := []string{"server_id", "id"}
	if r.site {
		fields = []string{"server_id", "site_id", "id"}
	}
	parts := strings.Split(req.ID, "/")
	base := len(fields) + 1
	if len(parts) <= base {
		importOrgIDs(ctx, req, resp, fields...)
		return
	}
	enabled := parts[base] == "true"
	if (!enabled && parts[base] != "false") || len(parts) > base+2 || (!enabled && len(parts) > base+1) {
		resp.Diagnostics.AddError("Invalid heartbeat settings", "Append /false, /true or /true/grace_period to the job import ID.")
		return
	}
	var grace int64
	if len(parts) == base+2 {
		var err error
		grace, err = orgNumericID(parts[base+1])
		if err != nil || !validHeartbeatGracePeriod(grace) {
			resp.Diagnostics.AddError("Invalid grace period", "Use 1, 2, 5, 10, 30 or 60 minutes.")
			return
		}
	}
	req.ID = strings.Join(parts[:base], "/")
	importOrgIDs(ctx, req, resp, fields...)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("heartbeat"), enabled)...)
	if grace != 0 {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("grace_period"), grace)...)
	}
}
