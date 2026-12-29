package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/mail"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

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

// Backup configurations are durable schedules. Running a backup and
// restoring an instance are separate, one-shot Forge operations.
var (
	_ resource.ResourceWithModifyPlan     = (*serverBackupConfigurationResource)(nil)
	_ resource.ResourceWithValidateConfig = (*serverBackupConfigurationResource)(nil)
	_ resource.Resource                   = (*serverBackupConfigurationResource)(nil)
	_ resource.ResourceWithConfigure      = (*serverBackupConfigurationResource)(nil)
	_ resource.ResourceWithImportState    = (*serverBackupConfigurationResource)(nil)
)

// NewServerBackupConfigurationResource returns a new
// laravelforge_server_backup_configuration resource.
func NewServerBackupConfigurationResource() resource.Resource {
	return &serverBackupConfigurationResource{}
}

type serverBackupConfigurationResource struct {
	client *client.Client
}

// serverBackupConfigurationAttributes mirrors the JSON:API "attributes" of a
// backup configuration. Forge accepts integer IDs and can return them as strings.
type serverBackupConfigurationAttributes struct {
	Name                string        `json:"name"`
	StorageProviderID   *int64        `json:"storage_provider_id"`
	Provider            string        `json:"provider"`
	Bucket              *string       `json:"bucket"`
	Directory           string        `json:"directory"`
	Schedule            string        `json:"schedule"`
	DisplayableSchedule string        `json:"displayable_schedule"`
	NextRunTime         string        `json:"next_run_time"`
	Status              string        `json:"status"`
	DayOfWeek           *int64        `json:"day_of_week"`
	Time                *string       `json:"time"`
	CronSchedule        *string       `json:"cron_schedule"`
	Retention           int64         `json:"retention"`
	NotifyEmail         *string       `json:"notify_email"`
	DatabaseIDs         []json.Number `json:"database_ids"`
	IncludeNewDatabases *bool         `json:"include_new_databases"`
}

type serverBackupConfigurationResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`

	// Forge uses different names for several schedule fields on read.
	StorageProviderID    types.Int64  `tfsdk:"storage_provider_id"`
	Frequency            types.String `tfsdk:"frequency"`
	Day                  types.String `tfsdk:"day"`
	Cron                 types.String `tfsdk:"cron"`
	DatabaseIDs          types.List   `tfsdk:"database_ids"`
	EffectiveDatabaseIDs types.List   `tfsdk:"effective_database_ids"`
	IncludeNewDatabases  types.Bool   `tfsdk:"include_new_databases"`
	NotificationEmail    types.String `tfsdk:"notification_email"`

	// Read/computed scalar attributes.
	Name                types.String `tfsdk:"name"`
	CloudProvider       types.String `tfsdk:"cloud_provider"`
	Bucket              types.String `tfsdk:"bucket"`
	Directory           types.String `tfsdk:"directory"`
	Schedule            types.String `tfsdk:"schedule"`
	DisplayableSchedule types.String `tfsdk:"displayable_schedule"`
	NextRunTime         types.String `tfsdk:"next_run_time"`
	Status              types.String `tfsdk:"status"`
	DayOfWeek           types.Int64  `tfsdk:"day_of_week"`
	Time                types.String `tfsdk:"time"`
	CronSchedule        types.String `tfsdk:"cron_schedule"`
	Retention           types.Int64  `tfsdk:"retention"`
	NotifyEmail         types.String `tfsdk:"notify_email"`
}

func (r *serverBackupConfigurationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_backup_configuration"
}

func (r *serverBackupConfigurationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a database backup schedule on a Forge server. Import as `organization/server_id/backup_configuration_id`. Removing a schedule leaves existing backup archives in storage.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server the backup configuration belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the backup configuration.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},

			// --- Write inputs (FLAT create/update body). ---
			"storage_provider_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the storage provider (credential) the backups are written to.",
				Required:            true,
			},
			"frequency": schema.StringAttribute{
				MarkdownDescription: "Choose `hourly`, `daily`, `weekly`, or `custom` for the backup frequency.",
				Required:            true,
			},
			"day": schema.StringAttribute{
				MarkdownDescription: "Day of week for weekly backups (`0`-`6`).",
				Optional:            true, Computed: true,
			},
			"cron": schema.StringAttribute{
				MarkdownDescription: "Cron expression for a custom backup schedule.",
				Optional:            true, Computed: true,
			},
			"database_ids": schema.ListAttribute{
				MarkdownDescription: "One or more unique database IDs to back up. Order has no effect on membership.",
				Required:            true,
				ElementType:         types.Int64Type,
			},
			"include_new_databases": schema.BoolAttribute{
				MarkdownDescription: "Automatically add new databases to this backup configuration. Automatically added databases are retained while enabled. To disable, first include every current `effective_database_ids` entry in `database_ids`. Remove unwanted entries in a later apply.",
				Optional:            true, Computed: true,
			},
			"effective_database_ids": schema.ListAttribute{
				MarkdownDescription: "Database IDs currently included by Forge, including automatically added databases.",
				ElementType:         types.Int64Type, Computed: true,
			},
			"notification_email": schema.StringAttribute{
				MarkdownDescription: "Email address notified on backup failure. Set to an empty string to clear the address.",
				Optional:            true, Computed: true,
			},

			// --- Read / computed scalar attributes. ---
			"name":                 schema.StringAttribute{MarkdownDescription: "Name of the backup configuration.", Optional: true, Computed: true},
			"bucket":               schema.StringAttribute{MarkdownDescription: "Storage bucket the backups are written to.", Optional: true, Computed: true},
			"directory":            schema.StringAttribute{MarkdownDescription: "Directory within the bucket.", Optional: true, Computed: true},
			"time":                 schema.StringAttribute{MarkdownDescription: "Local time of day for daily or weekly backups, in `HH:MM` format. Creation accepts any minute. The update contract lists only whole and half hours. Choose a supported time or a custom cron schedule before editing a schedule with other minutes.", Optional: true, Computed: true},
			"retention":            schema.Int64Attribute{MarkdownDescription: "Number of backups to retain, between 1 and 8760.", Required: true},
			"cloud_provider":       schema.StringAttribute{MarkdownDescription: "Storage provider reported by Forge. HCL reserves the original field name `provider`.", Computed: true},
			"schedule":             schema.StringAttribute{MarkdownDescription: "Schedule reported by Forge.", Computed: true},
			"displayable_schedule": schema.StringAttribute{MarkdownDescription: "Human-readable schedule.", Computed: true},
			"next_run_time":        schema.StringAttribute{MarkdownDescription: "Timestamp of the next scheduled run.", Computed: true},
			"status":               schema.StringAttribute{MarkdownDescription: "Provisioning status.", Computed: true},
			"day_of_week":          schema.Int64Attribute{MarkdownDescription: "Day of week the backup runs (`0`-`6`), if weekly.", Computed: true},
			"cron_schedule":        schema.StringAttribute{MarkdownDescription: "Custom cron schedule, if `frequency` is `custom`.", Computed: true},
			"notify_email":         schema.StringAttribute{MarkdownDescription: "Email address notified on backup events.", Computed: true},
		},
	}
}

func (r *serverBackupConfigurationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *serverBackupConfigurationResource) basePath(m *serverBackupConfigurationResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/database/backups", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

// writeBody builds the FLAT create/update request body. Create and Update share
// the same shape (CreateBackupConfigurationRequest == UpdateBackupConfigurationRequest).
func (r *serverBackupConfigurationResource) writeBody(ctx context.Context, m *serverBackupConfigurationResourceModel) (map[string]any, error) {
	body := map[string]any{
		"storage_provider_id": m.StorageProviderID.ValueInt64(),
		"frequency":           m.Frequency.ValueString(),
		"retention":           m.Retention.ValueInt64(),
	}

	ids := make([]int64, 0, len(m.DatabaseIDs.Elements()))
	if diags := m.DatabaseIDs.ElementsAs(ctx, &ids, false); diags.HasError() || len(ids) == 0 {
		return nil, fmt.Errorf("invalid database_ids")
	}
	if err := validateBackupIDs(ids); err != nil {
		return nil, err
	}
	body["database_ids"] = ids

	if !m.IncludeNewDatabases.IsNull() && !m.IncludeNewDatabases.IsUnknown() {
		body["include_new_databases"] = m.IncludeNewDatabases.ValueBool()
	}

	if !m.Name.IsNull() && !m.Name.IsUnknown() {
		body["name"] = m.Name.ValueString()
	}
	if !m.Bucket.IsNull() && !m.Bucket.IsUnknown() {
		body["bucket"] = m.Bucket.ValueString()
	}
	if !m.Directory.IsNull() && !m.Directory.IsUnknown() {
		body["directory"] = m.Directory.ValueString()
	}
	if m.Frequency.ValueString() == "weekly" && !m.Day.IsNull() && !m.Day.IsUnknown() {
		body["day"] = m.Day.ValueString()
	}
	if (m.Frequency.ValueString() == "daily" || m.Frequency.ValueString() == "weekly") && !m.Time.IsNull() && !m.Time.IsUnknown() {
		body["time"] = m.Time.ValueString()
	}
	if m.Frequency.ValueString() == "custom" && !m.Cron.IsNull() && !m.Cron.IsUnknown() {
		body["cron"] = m.Cron.ValueString()
	}
	if !m.NotificationEmail.IsNull() && !m.NotificationEmail.IsUnknown() {
		if m.NotificationEmail.ValueString() == "" {
			body["notification_email"] = nil
		} else {
			body["notification_email"] = m.NotificationEmail.ValueString()
		}
	}
	return body, nil
}

func (r *serverBackupConfigurationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, config serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body, err := r.writeBody(ctx, &config)
	if err != nil {
		resp.Diagnostics.AddError("Invalid backup configuration plan", err.Error())
		return
	}

	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&plan), body, func(item client.RawResource) (bool, error) {
		var a serverBackupConfigurationAttributes
		if err := item.Decode(&a); err != nil {
			return false, err
		}
		return a.matches(body)
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge backup configuration", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected backup configuration ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := r.waitForBackup(ctx, &plan, body); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read backup configuration after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverBackupConfigurationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	// A backup can be unnamed. The immutable ID and type are checked in
	// readInto, and a mutable display name may legitimately be empty.
	if retainPendingRead(ctx, req, resp, state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge backup configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (m *serverBackupConfigurationResourceModel) keepBackupDefaults(current serverBackupConfigurationResourceModel) {
	keep := func(configured *types.String, observed types.String) {
		if configured.IsNull() {
			*configured = observed
		}
	}
	keep(&m.Name, current.Name)
	keep(&m.Bucket, current.Bucket)
	keep(&m.Directory, current.Directory)
	keep(&m.NotificationEmail, current.NotificationEmail)
	if m.IncludeNewDatabases.IsNull() {
		m.IncludeNewDatabases = current.IncludeNewDatabases
	}
	switch m.Frequency.ValueString() {
	case "weekly":
		keep(&m.Day, current.Day)
		keep(&m.Time, current.Time)
	case "daily":
		keep(&m.Time, current.Time)
	case "custom":
		keep(&m.Cron, current.Cron)
	}
}

// Only required inputs must be known in the final plan. Optional computed
// fields left unknown by the framework use the fresh schedule, even when
// the raw configuration still contains a value hidden by ignore_changes.
func (m *serverBackupConfigurationResourceModel) prepareBackupUpdate() bool {
	if !configured(m.StorageProviderID) || !configured(m.Frequency) || !configured(m.Retention) || !configured(m.DatabaseIDs) {
		return false
	}
	for _, id := range m.DatabaseIDs.Elements() {
		if !configured(id) {
			return false
		}
	}
	for _, v := range []*types.String{&m.Name, &m.Bucket, &m.Directory, &m.NotificationEmail, &m.Time, &m.Day, &m.Cron} {
		if v.IsUnknown() {
			*v = types.StringNull()
		}
	}
	if m.IncludeNewDatabases.IsUnknown() {
		m.IncludeNewDatabases = types.BoolNull()
	}
	return true
}

func (r *serverBackupConfigurationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, previous serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &previous)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// The PUT contract accepts a complete schedule. Re-read before writing
	// so a retention change cannot reset an unmanaged bucket, directory,
	// notification address, time or automatic database membership.
	desired := plan
	if !req.Config.Raw.IsFullyKnown() || !desired.prepareBackupUpdate() {
		resp.Diagnostics.AddError("Incomplete backup settings", "Resolve the backup settings and database IDs before applying.")
		return
	}
	current := serverBackupConfigurationResourceModel{Organization: previous.Organization, ServerID: previous.ServerID, ID: previous.ID}
	if err := r.readInto(ctx, &current); err != nil {
		resp.Diagnostics.AddError("Unable to preserve existing backup settings", err.Error())
		return
	}
	if err := current.checkBackupSnapshot(ctx, previous, desired); err != nil {
		resp.Diagnostics.AddError("Cannot safely update the backup schedule", err.Error())
		return
	}
	desired.checkBackupUpdate(ctx, current, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	desired.keepBackupDefaults(current)
	body, err := r.writeBody(ctx, &desired)
	if err != nil {
		resp.Diagnostics.AddError("Invalid backup configuration plan", err.Error())
		return
	}
	if desired.IncludeNewDatabases.ValueBool() {
		previous.EffectiveDatabaseIDs = current.EffectiveDatabaseIDs
		if err := previous.retainAutomaticDatabases(ctx, body); err != nil {
			resp.Diagnostics.AddError("Unable to preserve automatic database assignments", err.Error())
			return
		}
	}

	itemPath := fmt.Sprintf("%s/%d", r.basePath(&plan), plan.ID.ValueInt64())
	if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge backup configuration", err.Error())
		return
	}
	if err := r.waitForBackup(ctx, &plan, body); err != nil {
		resp.Diagnostics.AddError("Unable to read backup configuration after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *serverBackupConfigurationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge backup configuration", err.Error())
	}
}

// ImportState accepts "organization/server_id/backup_configuration_id".
func (r *serverBackupConfigurationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// Refresh both the API attributes and their request-side equivalents.
func (r *serverBackupConfigurationResource) readInto(ctx context.Context, m *serverBackupConfigurationResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a serverBackupConfigurationAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "backupConfigurations"); err != nil {
		return err
	}
	return m.applyBackup(ctx, &a)
}

func (m *serverBackupConfigurationResourceModel) applyBackup(ctx context.Context, a *serverBackupConfigurationAttributes) error {
	actual, err := a.databaseIDs()
	if err != nil {
		return err
	}
	if actual != nil {
		list, diags := types.ListValueFrom(ctx, types.Int64Type, actual)
		if diags.HasError() {
			return fmt.Errorf("invalid database IDs returned by Forge")
		}
		m.EffectiveDatabaseIDs = list
		var requested []int64
		// Preserve the configured list order, including for servers that
		// automatically add databases after this resource was created.
		if m.DatabaseIDs.IsNull() || m.DatabaseIDs.IsUnknown() || m.DatabaseIDs.ElementsAs(ctx, &requested, false).HasError() || !backupMembershipMatches(requested, actual, a.IncludeNewDatabases != nil && *a.IncludeNewDatabases) {
			m.DatabaseIDs = list
		}
	} else if m.EffectiveDatabaseIDs.IsUnknown() {
		m.EffectiveDatabaseIDs = types.ListNull(types.Int64Type)
	}
	if a.IncludeNewDatabases != nil || m.IncludeNewDatabases.IsUnknown() {
		m.IncludeNewDatabases = types.BoolPointerValue(a.IncludeNewDatabases)
	}
	if frequency := a.frequency(); frequency != "" {
		m.Frequency = types.StringValue(frequency)
	}
	m.Day = types.StringNull()
	if a.DayOfWeek != nil {
		m.Day = types.StringValue(strconv.FormatInt(*a.DayOfWeek, 10))
	}
	m.Cron = types.StringPointerValue(a.CronSchedule)
	if a.NotifyEmail != nil || m.NotificationEmail.ValueString() != "" || m.NotificationEmail.IsUnknown() {
		m.NotificationEmail = types.StringPointerValue(a.NotifyEmail)
	}
	m.Name = types.StringValue(a.Name)
	m.StorageProviderID = types.Int64PointerValue(a.StorageProviderID)
	m.CloudProvider = types.StringValue(a.Provider)
	m.Bucket = types.StringPointerValue(a.Bucket)
	m.Directory = types.StringValue(a.Directory)
	m.Schedule = types.StringValue(a.Schedule)
	m.DisplayableSchedule = types.StringValue(a.DisplayableSchedule)
	m.NextRunTime = types.StringValue(a.NextRunTime)
	m.Status = types.StringValue(a.Status)
	m.DayOfWeek = types.Int64PointerValue(a.DayOfWeek)
	m.Time = a.backupTime()
	m.CronSchedule = types.StringPointerValue(a.CronSchedule)
	m.Retention = types.Int64Value(a.Retention)
	m.NotifyEmail = types.StringPointerValue(a.NotifyEmail)
	return nil
}

func (r *serverBackupConfigurationResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(config.StorageProviderID) && config.StorageProviderID.ValueInt64() <= 0 {
		resp.Diagnostics.AddAttributeError(path.Root("storage_provider_id"), "Invalid backup storage provider", "Specify a positive storage provider ID.")
	}
	if configured(config.NotificationEmail) && config.NotificationEmail.ValueString() != "" {
		email := config.NotificationEmail.ValueString()
		if address, err := mail.ParseAddress(email); err != nil || address.Address != email {
			resp.Diagnostics.AddAttributeError(path.Root("notification_email"), "Invalid backup notification email", "Provide a single email address or an empty string to clear it.")
		}
	}
	if !config.Frequency.IsUnknown() && !slices.Contains([]string{"hourly", "daily", "weekly", "custom"}, config.Frequency.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("frequency"), "Invalid backup frequency", "Choose hourly, daily, weekly or custom.")
	}
	config.checkBackupSchedule(&resp.Diagnostics)
	if !config.Retention.IsUnknown() && (config.Retention.ValueInt64() < 1 || config.Retention.ValueInt64() > 8760) {
		resp.Diagnostics.AddAttributeError(path.Root("retention"), "Invalid retention", "Specify between 1 and 8760 backups.")
	}
	if !config.Day.IsNull() && !config.Day.IsUnknown() && (len(config.Day.ValueString()) != 1 || !strings.Contains("0123456", config.Day.ValueString())) {
		resp.Diagnostics.AddAttributeError(path.Root("day"), "Invalid backup day", "Use a day from 0 to 6.")
	}
	if !config.Time.IsNull() && !config.Time.IsUnknown() {
		if _, err := time.Parse("15:04", config.Time.ValueString()); err != nil || len(config.Time.ValueString()) != 5 {
			resp.Diagnostics.AddAttributeError(path.Root("time"), "Invalid backup time", "Use 24-hour HH:MM format.")
		}
	}
	if utf8.RuneCountInString(config.Name.ValueString()) > 255 {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid backup name", "Use a name of at most 255 characters.")
	}
	if !config.DatabaseIDs.IsUnknown() {
		var ids []int64
		for _, id := range config.DatabaseIDs.Elements() {
			if id.IsUnknown() {
				return
			}
		}
		if config.DatabaseIDs.ElementsAs(ctx, &ids, false).HasError() || len(ids) == 0 || validateBackupIDs(ids) != nil {
			resp.Diagnostics.AddAttributeError(path.Root("database_ids"), "Invalid backup membership", "Provide one or more distinct positive database IDs.")
		}
	}
}

// A partial ignore can combine a retained frequency with parameters for a
// different schedule. Check both the raw configuration and the final values.
func (m serverBackupConfigurationResourceModel) checkBackupSchedule(diags *diag.Diagnostics) {
	if !configured(m.Frequency) {
		return
	}
	frequency := m.Frequency.ValueString()
	if configured(m.Day) && frequency != "weekly" {
		diags.AddAttributeError(path.Root("day"), "Unused backup day", "Only weekly backups accept day. Omit it for this frequency.")
	}
	if configured(m.Time) && frequency != "daily" && frequency != "weekly" {
		diags.AddAttributeError(path.Root("time"), "Unused backup time", "Only daily and weekly backups accept time. Omit it for this frequency.")
	}
	if configured(m.Cron) && frequency != "custom" {
		diags.AddAttributeError(path.Root("cron"), "Unused backup cron expression", "Only custom backups accept cron. Omit it for this frequency.")
	}
}

func validateBackupIDs(ids []int64) error {
	seen := make(map[int64]bool, len(ids))
	for _, id := range ids {
		if id <= 0 || seen[id] {
			return fmt.Errorf("database_ids must contain distinct positive integers")
		}
		seen[id] = true
	}
	return nil
}

func (a *serverBackupConfigurationAttributes) databaseIDs() ([]int64, error) {
	if a.DatabaseIDs == nil {
		return nil, nil
	}
	ids := make([]int64, 0, len(a.DatabaseIDs))
	for _, n := range a.DatabaseIDs {
		id, err := n.Int64()
		if err != nil {
			return nil, fmt.Errorf("invalid database ID in the Forge response")
		}
		ids = append(ids, id)
	}
	return ids, validateBackupIDs(ids)
}

func backupMembershipMatches(requested, actual []int64, allowExtra bool) bool {
	if !allowExtra && len(requested) != len(actual) {
		return false
	}
	members := make(map[int64]bool, len(actual))
	for _, id := range actual {
		members[id] = true
	}
	for _, id := range requested {
		if !members[id] {
			return false
		}
	}
	return true
}

func (m *serverBackupConfigurationResourceModel) retainAutomaticDatabases(ctx context.Context, body map[string]any) error {
	if m.EffectiveDatabaseIDs.IsNull() || m.DatabaseIDs.IsNull() {
		return nil
	}
	var previous, actual []int64
	if m.DatabaseIDs.ElementsAs(ctx, &previous, false).HasError() || m.EffectiveDatabaseIDs.ElementsAs(ctx, &actual, false).HasError() {
		return fmt.Errorf("invalid database IDs in the previous state")
	}
	requested := body["database_ids"].([]int64)
	for _, id := range actual {
		if !slices.Contains(previous, id) && !slices.Contains(requested, id) {
			requested = append(requested, id)
		}
	}
	body["database_ids"] = requested
	return nil
}

func (a *serverBackupConfigurationAttributes) frequency() string {
	switch f := strings.ToLower(a.Schedule); f {
	case "hourly", "daily", "weekly", "custom":
		return f
	}
	// Older responses can contain a cron expression in schedule.
	switch {
	case a.CronSchedule != nil && *a.CronSchedule != "":
		return "custom"
	case a.DayOfWeek != nil:
		return "weekly"
	case a.Time != nil && *a.Time != "":
		return "daily"
	case a.Schedule == "0 * * * *":
		return "hourly"
	}
	return ""
}

func (a *serverBackupConfigurationAttributes) backupTime() types.String {
	if a.Time != nil && len(*a.Time) == 8 && strings.HasSuffix(*a.Time, ":00") {
		return types.StringValue((*a.Time)[:5])
	}
	return types.StringPointerValue(a.Time)
}

// Match all observable requested fields. This also distinguishes backups on
// the same provider with different databases or schedules.
func (a *serverBackupConfigurationAttributes) matches(body map[string]any) (bool, error) {
	if a.StorageProviderID == nil || *a.StorageProviderID != body["storage_provider_id"] || a.Retention != body["retention"] {
		return false, nil
	}
	if frequency := a.frequency(); frequency == "" || frequency != body["frequency"] {
		return false, nil
	}
	if requested, ok := body["include_new_databases"]; ok {
		if a.IncludeNewDatabases == nil {
			return false, fmt.Errorf("the Forge response did not specify whether new databases are included")
		}
		if requested != *a.IncludeNewDatabases {
			return false, nil
		}
	}
	day := ""
	if a.DayOfWeek != nil {
		day = strconv.FormatInt(*a.DayOfWeek, 10)
	}
	for k, actual := range map[string]string{
		"name": a.Name, "directory": a.Directory, "bucket": types.StringPointerValue(a.Bucket).ValueString(),
		"time": a.backupTime().ValueString(), "day": day, "cron": types.StringPointerValue(a.CronSchedule).ValueString(),
		"notification_email": types.StringPointerValue(a.NotifyEmail).ValueString(),
	} {
		if value, ok := body[k]; ok && value != actual && (value != nil || actual != "") {
			return false, nil
		}
	}
	ids, err := a.databaseIDs()
	if err != nil {
		return false, err
	}
	if len(ids) == 0 {
		return false, fmt.Errorf("the Forge response omitted the database IDs needed to verify the backup schedule")
	}
	return backupMembershipMatches(body["database_ids"].([]int64), ids, a.IncludeNewDatabases != nil && *a.IncludeNewDatabases), nil
}

func (r *serverBackupConfigurationResource) waitForBackup(ctx context.Context, m *serverBackupConfigurationResourceModel, body map[string]any) error {
	endpoint := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	return r.client.WaitFor(ctx, func() (bool, error) {
		var a serverBackupConfigurationAttributes
		rawID, err := r.client.Get(ctx, endpoint, &a)
		if err != nil {
			if client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		if id, err := orgNumericID(rawID); err != nil || id != m.ID.ValueInt64() {
			return false, fmt.Errorf("unexpected backup configuration identifier in Forge response")
		}
		if ready, err := serverItemReady(a.Status); err != nil || !ready {
			return false, err
		}
		if ok, err := a.matches(body); !ok || err != nil {
			return false, err
		}
		return true, m.applyBackup(ctx, &a)
	})
}

// Guard destructive changes at plan time and check again against a fresh
// response at apply time, since Forge can add databases between the two.
func (r *serverBackupConfigurationResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() || req.State.Raw.IsNull() || req.Plan.Raw.Equal(req.State.Raw) {
		return
	}
	var config, prior serverBackupConfigurationResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || !config.Organization.Equal(prior.Organization) || !config.ServerID.Equal(prior.ServerID) {
		return
	}
	config.checkBackupUpdate(ctx, prior, &resp.Diagnostics)
}

func (m serverBackupConfigurationResourceModel) checkBackupUpdate(ctx context.Context, prior serverBackupConfigurationResourceModel, diags *diag.Diagnostics) {
	m.checkBackupSchedule(diags)
	if configured(m.StorageProviderID) && !m.StorageProviderID.Equal(prior.StorageProviderID) {
		if m.Directory.IsNull() && prior.Directory.ValueString() != "" || m.Bucket.IsNull() && prior.Bucket.ValueString() != "" {
			diags.AddAttributeError(path.Root("storage_provider_id"), "Confirm the new storage destination", "Specify the bucket and directory for the new storage provider. Forge does not identify inherited defaults and copying the old destination could send backups to the wrong location.")
		}
	} else if (m.Bucket.IsNull() && prior.Bucket.ValueString() != "") || (m.Directory.IsNull() && prior.Directory.ValueString() != "") {
		diags.AddAttributeWarning(path.Root("storage_provider_id"), "Preserving the effective backup destination", "Forge does not distinguish inherited defaults from overrides. Updating this schedule sends the current bucket and directory and may pin their effective values. Configure the destination explicitly to confirm it.")
	}
	if prior.IncludeNewDatabases.ValueBool() && configured(m.IncludeNewDatabases) && !m.IncludeNewDatabases.ValueBool() {
		var selected, actual []int64
		if !m.DatabaseIDs.IsUnknown() && !prior.EffectiveDatabaseIDs.IsUnknown() &&
			!m.DatabaseIDs.ElementsAs(ctx, &selected, false).HasError() && !prior.EffectiveDatabaseIDs.ElementsAs(ctx, &actual, false).HasError() &&
			!backupMembershipMatches(actual, selected, true) {
			diags.AddAttributeError(path.Root("database_ids"), "Preserve automatic database assignments", "Include all current effective_database_ids in database_ids when disabling include_new_databases. Remove unwanted assignments in a subsequent apply.")
		}
	}
	m.keepBackupDefaults(prior)
	if (m.Frequency.ValueString() == "daily" || m.Frequency.ValueString() == "weekly") && configured(m.Time) {
		value := m.Time.ValueString()
		if _, err := time.Parse("15:04", value); err != nil || len(value) != 5 || (!strings.HasSuffix(value, ":00") && !strings.HasSuffix(value, ":30")) {
			diags.AddAttributeError(path.Root("time"), "Backup time cannot be preserved by this update", "Forge documents half-hour intervals for updates. Select an explicit whole or half hour, or use a custom cron schedule for the required minute. The provider will not round the time.")
		}
	}
}

func (m serverBackupConfigurationResourceModel) checkBackupSnapshot(ctx context.Context, prior, desired serverBackupConfigurationResourceModel) error {
	if ready, err := serverItemReady(m.Status.ValueString()); err != nil || !ready {
		return fmt.Errorf("the backup configuration is not ready for updates. Check its status in Forge before retrying")
	}
	var currentIDs, oldIDs []int64
	if m.StorageProviderID.ValueInt64() < 1 || m.IncludeNewDatabases.IsNull() || m.Frequency.ValueString() == "" || m.Retention.ValueInt64() < 1 ||
		m.EffectiveDatabaseIDs.IsNull() || m.EffectiveDatabaseIDs.ElementsAs(ctx, &currentIDs, false).HasError() || len(currentIDs) == 0 {
		return fmt.Errorf("the Forge response did not include a complete schedule, storage provider and database membership. Check the backup configuration in Forge before retrying")
	}
	// An incomplete import cannot distinguish intentional removals from
	// newly discovered databases. An explicit takeover must cover them all.
	if !configured(prior.DatabaseIDs) {
		var selected []int64
		if desired.DatabaseIDs.ElementsAs(ctx, &selected, false).HasError() || !backupMembershipMatches(currentIDs, selected, true) {
			return fmt.Errorf("previous database assignments were unavailable. Refresh and review a new plan before removing databases")
		}
	}
	snapshot := prior.EffectiveDatabaseIDs
	if !configured(snapshot) {
		snapshot = prior.DatabaseIDs
	}
	if configured(snapshot) && (snapshot.ElementsAs(ctx, &oldIDs, false).HasError() || !backupMembershipMatches(oldIDs, currentIDs, m.IncludeNewDatabases.ValueBool())) {
		return fmt.Errorf("database membership changed after planning. Refresh and review a new plan")
	}
	if !m.StorageProviderID.Equal(prior.StorageProviderID) || !m.Frequency.Equal(prior.Frequency) || !m.Retention.Equal(prior.Retention) ||
		(!prior.IncludeNewDatabases.IsNull() && !m.IncludeNewDatabases.Equal(prior.IncludeNewDatabases)) {
		return fmt.Errorf("backup settings changed after planning. Refresh and review a new plan")
	}
	// A managed optional field may have changed between plan and apply.
	// Omitted fields use the fresh value. Avoid overwriting a third value
	// while allowing an edit that has already converged outside Terraform.
	for _, field := range []struct {
		name                        string
		before, current, configured types.String
	}{
		{"name", prior.Name, m.Name, desired.Name},
		{"bucket", prior.Bucket, m.Bucket, desired.Bucket},
		{"directory", prior.Directory, m.Directory, desired.Directory},
		{"notification_email", prior.NotificationEmail, m.NotificationEmail, desired.NotificationEmail},
		{"day", prior.Day, m.Day, desired.Day},
		{"time", prior.Time, m.Time, desired.Time},
		{"cron", prior.Cron, m.Cron, desired.Cron},
	} {
		if configured(field.configured) && !field.before.IsUnknown() && field.before.ValueString() != field.current.ValueString() && field.current.ValueString() != field.configured.ValueString() {
			return fmt.Errorf("backup %s changed after planning. Refresh and review a new plan", field.name)
		}
	}
	return nil
}
