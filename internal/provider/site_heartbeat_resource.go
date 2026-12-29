package provider

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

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
	_ resource.Resource                   = (*siteHeartbeatResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteHeartbeatResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteHeartbeatResource)(nil)
	_ resource.ResourceWithImportState    = (*siteHeartbeatResource)(nil)
)

// NewSiteHeartbeatResource returns a new laravelforge_site_heartbeat resource.
func NewSiteHeartbeatResource() resource.Resource {
	return &siteHeartbeatResource{}
}

type siteHeartbeatResource struct {
	client *client.Client
}

// siteHeartbeatAttributes mirrors the JSON:API "attributes" of a heartbeat.
type siteHeartbeatAttributes struct {
	Name            string  `json:"name"`
	Status          *string `json:"status"`
	GracePeriod     int64   `json:"grace_period"`
	Frequency       int64   `json:"frequency"`
	CustomFrequency *string `json:"custom_frequency"`
	PingURL         *string `json:"ping_url"`
}

type siteHeartbeatResourceModel struct {
	Organization    types.String `tfsdk:"organization"`
	ServerID        types.Int64  `tfsdk:"server_id"`
	SiteID          types.Int64  `tfsdk:"site_id"`
	ID              types.Int64  `tfsdk:"id"`
	Name            types.String `tfsdk:"name"`
	Status          types.String `tfsdk:"status"`
	GracePeriod     types.Int64  `tfsdk:"grace_period"`
	Frequency       types.Int64  `tfsdk:"frequency"`
	CustomFrequency types.String `tfsdk:"custom_frequency"`
	PingURL         types.String `tfsdk:"ping_url"`
}

func (r *siteHeartbeatResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_heartbeat"
}

func (r *siteHeartbeatResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Monitors a Laravel Forge site by expecting regular pings. Import with `organization/server_id/site_id/heartbeat_id`. Protect access to the state file because it contains the ping URL.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server that owns the site.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the site the heartbeat belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the heartbeat.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The heartbeat name, up to 255 characters.",
				Required:            true,
			},
			"grace_period": schema.Int64Attribute{
				MarkdownDescription: "The duration (in minutes) after which a heartbeat is considered missing. One of 1, 2, 5, 10, 30, 60.",
				Required:            true,
			},
			"frequency": schema.Int64Attribute{
				MarkdownDescription: "The interval (in minutes) at which the client is expected to send a ping. One of 1, 5, 10, 30, 60, 1440, 10080, 312480, or -1 for a custom frequency.",
				Required:            true,
			},
			"custom_frequency": schema.StringAttribute{
				MarkdownDescription: "Cron expression. Required only with `frequency = -1`.",
				Optional:            true,
			},
			"status":   schema.StringAttribute{MarkdownDescription: "Current heartbeat status (`pending`, `beating`, or `missing`).", Computed: true},
			"ping_url": schema.StringAttribute{MarkdownDescription: "Private URL used to report a heartbeat.", Sensitive: true, Computed: true},
		},
	}
}

func (r *siteHeartbeatResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m *siteHeartbeatResourceModel) basePath() string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/sites/%d/heartbeats", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64(), m.SiteID.ValueInt64())
}

func (r *siteHeartbeatResource) writeBody(m *siteHeartbeatResourceModel) map[string]any {
	body := map[string]any{
		"name":         m.Name.ValueString(),
		"grace_period": m.GracePeriod.ValueInt64(),
		"frequency":    m.Frequency.ValueInt64(),
	}
	if m.Frequency.ValueInt64() == -1 && !m.CustomFrequency.IsNull() && !m.CustomFrequency.IsUnknown() {
		body["custom_frequency"] = m.CustomFrequency.ValueString()
	}
	return body
}

func (r *siteHeartbeatResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	idStr, err := r.client.Write(ctx, "POST", plan.basePath(), r.writeBody(&plan), nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge heartbeat", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected heartbeat ID", "Forge did not return a positive heartbeat ID. Check existing heartbeats before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)
	plan.Status, plan.PingURL = types.StringNull(), types.StringNull()

	if err := plan.read(ctx, r.client); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, types.StringNull(), err, "") {
			return
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Unable to read heartbeat after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteHeartbeatResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := state.read(ctx, r.client)
	if retainPendingRead(ctx, req, resp, types.StringNull(), err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge heartbeat", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteHeartbeatResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	itemPath := fmt.Sprintf("%s/%d", plan.basePath(), plan.ID.ValueInt64())
	if _, err := r.client.Write(ctx, "PUT", itemPath, r.writeBody(&plan), nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge heartbeat", err.Error())
		return
	}
	if err := plan.read(ctx, r.client); err != nil {
		resp.Diagnostics.AddError("Unable to read heartbeat after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteHeartbeatResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", state.basePath(), state.ID.ValueInt64())
	if err := r.client.Delete(ctx, itemPath); err != nil && !client.NotFound(err) {
		resp.Diagnostics.AddError("Unable to delete Forge heartbeat", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/heartbeat_id".
func (r *siteHeartbeatResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id", "id")
}

func validHeartbeatGracePeriod(grace int64) bool {
	return slices.Contains([]int64{1, 2, 5, 10, 30, 60}, grace)
}

func (r *siteHeartbeatResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !m.Name.IsNull() && !m.Name.IsUnknown() && (strings.TrimSpace(m.Name.ValueString()) == "" || utf8.RuneCountInString(m.Name.ValueString()) > 255) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid heartbeat name", "Use a non-empty name of at most 255 characters.")
	}
	if !m.GracePeriod.IsNull() && !m.GracePeriod.IsUnknown() && !validHeartbeatGracePeriod(m.GracePeriod.ValueInt64()) {
		resp.Diagnostics.AddAttributeError(path.Root("grace_period"), "Invalid heartbeat grace period", "Choose 1, 2, 5, 10, 30 or 60 minutes.")
	}
	if m.Frequency.IsNull() || m.Frequency.IsUnknown() {
		return
	}
	switch m.Frequency.ValueInt64() {
	case -1:
		if !m.CustomFrequency.IsUnknown() && strings.TrimSpace(m.CustomFrequency.ValueString()) == "" {
			resp.Diagnostics.AddAttributeError(path.Root("custom_frequency"), "Missing heartbeat schedule", "Supply a cron expression when frequency is -1.")
		}
	case 1, 5, 10, 30, 60, 1440, 10080, 312480:
		if !m.CustomFrequency.IsNull() && !m.CustomFrequency.IsUnknown() {
			resp.Diagnostics.AddAttributeError(path.Root("custom_frequency"), "Unexpected heartbeat schedule", "Set frequency to -1 to use custom_frequency.")
		}
	default:
		resp.Diagnostics.AddAttributeError(path.Root("frequency"), "Invalid heartbeat frequency", "Choose 1, 5, 10, 30, 60, 1440, 10080, 312480 or -1 for a custom schedule.")
	}
}

// Reuse the same null handling for refresh, import and data source reads.
func (m *siteHeartbeatResourceModel) read(ctx context.Context, c *client.Client) error {
	itemPath := fmt.Sprintf("%s/%d", m.basePath(), m.ID.ValueInt64())
	var a siteHeartbeatAttributes
	item, err := readTypedResource(ctx, c, itemPath, "heartbeats")
	if err != nil {
		return err
	}
	if err := item.Decode(&a); err != nil {
		return err
	}
	if err = validateProcessRead(item.ID, m.ID, a.Name != "" && a.Frequency != 0 && a.GracePeriod > 0); err != nil {
		return err
	}
	m.setAttributes(a)
	return nil
}

func (m *siteHeartbeatResourceModel) setAttributes(a siteHeartbeatAttributes) {
	m.Name = types.StringValue(a.Name)
	m.Status = types.StringPointerValue(a.Status)
	m.GracePeriod = types.Int64Value(a.GracePeriod)
	m.Frequency = types.Int64Value(a.Frequency)
	m.CustomFrequency = types.StringNull()
	if a.Frequency == -1 {
		m.CustomFrequency = types.StringPointerValue(a.CustomFrequency)
	}
	m.PingURL = types.StringPointerValue(a.PingURL)
}
