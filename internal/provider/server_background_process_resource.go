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
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*serverBackgroundProcessResource)(nil)
	_ resource.ResourceWithImportState    = (*serverBackgroundProcessResource)(nil)
	_ resource.ResourceWithValidateConfig = (*serverBackgroundProcessResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*serverBackgroundProcessResource)(nil)
	_ resource.ResourceWithMoveState      = (*serverBackgroundProcessResource)(nil)
)

// NewServerBackgroundProcessResource manages a Forge supervisor process.
func NewServerBackgroundProcessResource() resource.Resource {
	return &serverBackgroundProcessResource{}
}

// Only the canonical resource accepts moves. All three names use the same
// lifecycle and state shape, including the write-only creation options.
type serverBackgroundProcessResource struct{ backgroundProcessResource }

type backgroundProcessResource struct {
	client *client.Client
}

type serverBackgroundProcessAttributes struct {
	Command   string  `json:"command"`
	User      string  `json:"user"`
	Directory *string `json:"directory"`
	Processes *int64  `json:"processes"`
	Status    string  `json:"status"`
	CreatedAt string  `json:"created_at"`
}

type serverBackgroundProcessResourceModel struct {
	serverBackgroundProcessDataSourceModel
	Name            types.String `tfsdk:"name"`
	Running         types.Bool   `tfsdk:"running"`
	SiteID          types.Int64  `tfsdk:"site_id"`
	StartSecs       types.Int64  `tfsdk:"startsecs"`
	StopWaitSecs    types.Int64  `tfsdk:"stopwaitsecs"`
	StopSignal      types.String `tfsdk:"stopsignal"`
	Config          types.String `tfsdk:"config"`
	ConfigWO        types.String `tfsdk:"config_wo"`
	ConfigWOVersion types.Int64  `tfsdk:"config_wo_version"`
}

func (r *serverBackgroundProcessResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_background_process"
}

func (r *backgroundProcessResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Laravel Forge background process, including queue workers and daemons. Import with `organization/server_id/background_process_id`. " +
			"The name, Supervisor configuration and running state can be updated in place. Forge omits the name, site association, timing options, stop signal and configuration from reads. Preserve these inputs in your configuration and review the plan after import. " +
			"To migrate an existing `laravelforge_worker` or `laravelforge_daemon`, change its resource type, retain its arguments, set `name` and `processes` and use a `moved` block. Manage each process under only one address.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the server running this process.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the background process.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"type": schema.StringAttribute{MarkdownDescription: "JSON:API resource type.", Computed: true},
			"name": schema.StringAttribute{MarkdownDescription: "Display name sent to Forge on creation and updates. Forge omits it from reads.", Required: true},
			"site_id": schema.Int64Attribute{
				MarkdownDescription: "Associated site ID. Changing this replaces the process.",
				Optional:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"command": schema.StringAttribute{
				MarkdownDescription: "Command to run. Changing this replaces the process.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"user": schema.StringAttribute{
				MarkdownDescription: "System account to run as, `root` or `forge`. Changing this replaces the process.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"directory": schema.StringAttribute{
				MarkdownDescription: "Working directory. Setting a different directory replaces the process. Omit to use the directory chosen by Forge.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()},
			},
			"processes": schema.Int64Attribute{
				MarkdownDescription: "Number of concurrent processes, at least one. Changing this replaces the process.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"startsecs": schema.Int64Attribute{
				MarkdownDescription: "Minimum runtime in seconds for a successful start. Set at creation.",
				Optional:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"stopwaitsecs": schema.Int64Attribute{
				MarkdownDescription: "Seconds to wait for a graceful shutdown. Set at creation.",
				Optional:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"stopsignal": schema.StringAttribute{
				MarkdownDescription: "Signal to request shutdown, such as `SIGTERM`. Set at creation.",
				Optional:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"config": schema.StringAttribute{
				MarkdownDescription: "Supervisor configuration applied after creation or on update. This sensitive value is stored in state. Removing the configuration replaces the process to restore Forge defaults.",
				Optional:            true,
				Sensitive:           true,
			},
			"config_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only alternative to `config` for OpenTofu or Terraform 1.11 and later. Supply `config_wo_version` to track changes. The value is omitted from plans and state.",
				Optional:            true,
				Sensitive:           true,
				WriteOnly:           true,
			},
			"config_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision of `config_wo`. Increment to send a new configuration. Removing the configuration replaces the process to restore Forge defaults.",
				Optional:            true,
			},
			"running": schema.BoolAttribute{
				MarkdownDescription: "Manage the current run state using Forge start and stop actions. Omit to observe status without controlling execution. A new process may run briefly before Forge can stop it. This setting does not change Supervisor autostart.",
				Optional:            true,
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Runtime status reported by Forge.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
}

func (r *backgroundProcessResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *backgroundProcessResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	for name, v := range map[string]types.String{"name": m.Name, "command": m.Command} {
		if !v.IsNull() && !v.IsUnknown() && strings.TrimSpace(v.ValueString()) == "" {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Empty background process argument", name+" must not be empty.")
		}
	}
	if !m.User.IsUnknown() && !m.User.IsNull() && m.User.ValueString() != "root" && m.User.ValueString() != "forge" {
		resp.Diagnostics.AddAttributeError(path.Root("user"), "Invalid process user", "Forge accepts root or forge when creating a background process.")
	}
	for name, v := range map[string]types.Int64{"processes": m.Processes, "site_id": m.SiteID, "startsecs": m.StartSecs, "stopwaitsecs": m.StopWaitSecs} {
		minimum := int64(0)
		if name == "processes" || name == "site_id" {
			minimum = 1
		}
		if !v.IsNull() && !v.IsUnknown() && v.ValueInt64() < minimum {
			resp.Diagnostics.AddAttributeError(path.Root(name), "Invalid process setting", fmt.Sprintf("%s must be at least %d.", name, minimum))
		}
	}
	validateProcessSecret("config", m.Config, m.ConfigWO, m.ConfigWOVersion, &resp.Diagnostics)
}

// The regular argument predates write-only attributes. Never copy a write-only
// input into the corresponding regular attribute or include it in diagnostics.
func validateProcessSecret(key string, value, writeOnly types.String, revision types.Int64, diags *diag.Diagnostics) {
	if value.IsUnknown() || writeOnly.IsUnknown() || revision.IsUnknown() {
		return
	}
	if !value.IsNull() && !writeOnly.IsNull() {
		diags.AddAttributeError(path.Root(key+"_wo"), "Conflicting arguments", "Choose either "+key+" or "+key+"_wo.")
	}
	if writeOnly.IsNull() != revision.IsNull() || (!revision.IsNull() && revision.ValueInt64() < 1) {
		diags.AddAttributeError(path.Root(key+"_wo_version"), "Invalid write-only revision", "Provide "+key+"_wo and a positive "+key+"_wo_version together.")
	}
}

// Forge never returns the Supervisor file. After a successful identity
// refresh, keep the configured value or revision to detect its removal and
// carry only the need for one explicit reapplication in private state.
const retrySupervisorKey = "forge_retry_supervisor"

func (r *backgroundProcessResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var old, plan serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// PUT accepts a configuration string but cannot restore the generated file.
	if plan.Config.IsNull() && plan.ConfigWOVersion.IsNull() {
		if !old.Config.IsNull() {
			resp.RequiresReplace.Append(path.Root("config"))
		}
		if !old.ConfigWOVersion.IsNull() {
			resp.RequiresReplace.Append(path.Root("config_wo_version"))
		}
		return
	}
	if req.Private != nil {
		retry, d := req.Private.GetKey(ctx, retrySupervisorKey)
		resp.Diagnostics.Append(d...)
		if len(retry) > 0 {
			// A repeated PUT may change runtime status even when the file
			// or its revision matches the last requested value.
			resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("status"), types.StringUnknown())...)
		}
	}
}

func (m *serverBackgroundProcessResourceModel) itemPath() string {
	return fmt.Sprintf("%s/%d", backgroundProcessesPath(m.Organization, m.ServerID), m.ID.ValueInt64())
}

func (m *serverBackgroundProcessResourceModel) processName() string {
	if m.Name.IsNull() {
		return daemonDefaultName
	}
	return m.Name.ValueString()
}

func (m *serverBackgroundProcessResourceModel) createBody() map[string]any {
	n := m.Processes.ValueInt64()
	if m.Processes.IsNull() || m.Processes.IsUnknown() {
		n = 1
	}
	body := map[string]any{"name": m.processName(), "command": m.Command.ValueString(), "user": m.User.ValueString(), "processes": n}
	if !m.SiteID.IsNull() {
		body["site_id"] = m.SiteID.ValueInt64()
	}
	if !m.Directory.IsNull() && !m.Directory.IsUnknown() {
		body["directory"] = m.Directory.ValueString()
	}
	if !m.StartSecs.IsNull() {
		body["startsecs"] = m.StartSecs.ValueInt64()
	}
	if !m.StopWaitSecs.IsNull() {
		body["stopwaitsecs"] = m.StopWaitSecs.ValueInt64()
	}
	if !m.StopSignal.IsNull() {
		body["stopsignal"] = m.StopSignal.ValueString()
	}
	return body
}

func (m *serverBackgroundProcessResourceModel) supervisorConfig(ctx context.Context, config tfsdk.Config, diags *diag.Diagnostics) types.String {
	if m.ConfigWOVersion.IsNull() {
		return m.Config
	}
	var value types.String
	diags.Append(config.GetAttribute(ctx, path.Root("config_wo"), &value)...)
	if value.IsUnknown() || value.IsNull() {
		diags.AddAttributeError(path.Root("config_wo"), "Missing Supervisor configuration", "Supply config_wo when setting config_wo_version.")
	}
	return value
}

func (r *backgroundProcessResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var m serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config := m.supervisorConfig(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	rawID, err := r.client.Write(ctx, "POST", backgroundProcessesPath(m.Organization, m.ServerID), m.createBody(), nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge background process", err.Error())
		return
	}
	id, err := orgNumericID(rawID)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected background process ID", "Forge did not return a positive process ID. Check existing processes before retrying.")
		return
	}
	m.ID = types.Int64Value(id)
	m.ConfigWO = types.StringNull()
	m.Type, m.Status, m.CreatedAt = types.StringNull(), types.StringNull(), types.StringNull()
	if m.Directory.IsUnknown() {
		m.Directory = types.StringNull()
	}
	if m.Processes.IsUnknown() {
		m.Processes = types.Int64Value(1)
	}
	// The create endpoint provisions a template. A custom Supervisor file
	// requires a separate PUT once that template has been installed.
	err = r.waitForProcess(ctx, &m, pendingInitial)
	if retainAcceptedCreate(ctx, req, resp, m.ID, m.Status, err, "Custom Supervisor settings and runtime actions have not run. Apply again once the process is installed.") {
		return
	}
	if err == nil && !config.IsNull() {
		err = r.updateProcess(ctx, &m, config)
		if retainInterruptedConfirmation(ctx, req, resp, m.ID, m.Status, err, pendingSupervisor, "Forge does not expose the Supervisor configuration. The next ready refresh will plan to reapply it in place.") {
			return
		}
	}
	if err != nil {
		m.Config, m.ConfigWOVersion = types.StringNull(), types.Int64Null()
	} else {
		err = r.reconcileRunning(ctx, &m)
		if retainInterruptedConfirmation(ctx, req, resp, m.ID, m.Status, err, pendingAction, "Refresh the running status before applying further start or stop actions.") {
			return
		}
	}
	// Keep the new identity even if provisioning or the follow-up PUT failed.
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
	if err != nil {
		resp.Diagnostics.AddError("Unable to finish creating Forge background process", err.Error())
	}
}

func (m *serverBackgroundProcessResourceModel) read(ctx context.Context, c *client.Client) error {
	previous := m.serverBackgroundProcessDataSourceModel
	if err := m.serverBackgroundProcessDataSourceModel.read(ctx, c); err != nil {
		return err
	}
	// A stopped process may report zero workers. Zero isn't a valid
	// requested count, so keep the last known positive configuration.
	if m.Processes.ValueInt64() == 0 && m.Status.ValueString() != "running" && previous.Processes.ValueInt64() > 0 {
		m.Processes = previous.Processes
	}
	if sameServerCommand(previous.Command.ValueString(), m.Command.ValueString()) {
		m.Command = previous.Command
	}
	return nil
}

func (r *backgroundProcessResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var m serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	phase := pendingConfirmation(ctx, req, resp)
	err := m.read(ctx, r.client)
	if err == nil && phase != "" {
		// Only a stable runtime or an explicit terminal status can resolve
		// an outstanding action. Future states must not imply success.
		_, stable := processRunState(m.Status.ValueString())
		if _, terminal := serverItemReady(m.Status.ValueString()); !stable && terminal == nil {
			retainProvisioningState(ctx, req, resp, m.Status)
			return
		}
	}
	if retainPendingRead(ctx, req, resp, m.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge background process", err.Error())
		return
	}
	switch phase {
	case pendingInitial:
		// Installation stopped before the first custom configuration PUT.
		m.Config, m.ConfigWOVersion = types.StringNull(), types.Int64Null()
	case pendingSupervisor:
		// The write was accepted. Removing a possibly installed file must
		// still replace the process to restore the generated default.
		if resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, retrySupervisorKey, []byte("true"))...)
		}
	}
	// An omitted argument must never take ownership of runtime changes.
	if configured(m.Running) {
		if actual, stable := processRunState(m.Status.ValueString()); stable {
			m.Running = types.BoolValue(actual)
		} else if m.Status.ValueString() == "fatal" {
			m.Running = types.BoolValue(false)
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func (r *backgroundProcessResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var m, old serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &m)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var retry []byte
	if req.Private != nil {
		var d diag.Diagnostics
		retry, d = req.Private.GetKey(ctx, retrySupervisorKey)
		resp.Diagnostics.Append(d...)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	config := types.StringNull()
	if len(retry) > 0 || !m.Config.Equal(old.Config) || !m.ConfigWOVersion.Equal(old.ConfigWOVersion) {
		config = m.supervisorConfig(ctx, req.Config, &resp.Diagnostics)
		if resp.Diagnostics.HasError() {
			return
		}
	}
	m.ConfigWO = types.StringNull()
	var err error
	if !m.Name.Equal(old.Name) || configured(config) {
		err = r.updateProcess(ctx, &m, config)
	} else {
		err = r.waitForProcess(ctx, &m, "")
	}
	if err == nil {
		err = r.reconcileRunning(ctx, &m)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to update Forge background process", err.Error())
		return
	}
	if len(retry) > 0 && resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, retrySupervisorKey, nil)...)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &m)...)
}

func processRunState(status string) (running, stable bool) {
	switch status {
	case "running":
		return true, true
	case "stopped", "exited":
		return false, true
	default:
		return false, false
	}
}

func (r *backgroundProcessResource) reconcileRunning(ctx context.Context, m *serverBackgroundProcessResourceModel) error {
	if !configured(m.Running) {
		return nil
	}
	want := m.Running.ValueBool()
	running, stable := processRunState(m.Status.ValueString())
	if !stable {
		return fmt.Errorf("cannot control a background process without a stable runtime status")
	}
	if want == running {
		return nil
	}
	action := "stop"
	if want {
		action = "start"
	}
	// Keep the observed state if Forge rejects or cannot confirm the action.
	m.Running = types.BoolValue(running)
	if _, err := r.client.Write(ctx, "POST", m.itemPath()+"/actions", map[string]string{"action": action}, nil); err != nil {
		return err
	}
	return r.client.WaitFor(ctx, func() (bool, error) {
		if err := m.read(ctx, r.client); err != nil {
			return false, err
		}
		switch m.Status.ValueString() {
		case "fatal", "removing":
			return false, fmt.Errorf("unable to confirm the background process action, check the process status and log in Forge")
		}
		actual, stable := processRunState(m.Status.ValueString())
		if stable {
			m.Running = types.BoolValue(actual)
		}
		return stable && actual == want, nil
	})
}

func (r *backgroundProcessResource) updateProcess(ctx context.Context, m *serverBackgroundProcessResourceModel, config types.String) error {
	body := map[string]any{"name": m.processName()}
	if !config.IsNull() {
		body["config"] = config.ValueString()
	}
	if err := r.client.UpdateAsync(ctx, m.itemPath(), body, "backgroundProcesses", m.ID.ValueInt64()); err != nil {
		return err
	}
	return r.waitForProcess(ctx, m, pendingSupervisor)
}

func (r *backgroundProcessResource) waitForProcess(ctx context.Context, m *serverBackgroundProcessResourceModel, phase confirmationPhase) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		if err := m.read(ctx, r.client); err != nil {
			if phase == pendingInitial && client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		switch m.Status.ValueString() {
		case "unknown":
			// A GET immediately after POST or PUT may be inconclusive. Before
			// sending a new command we must know the current runtime state.
			if phase == "" {
				return false, fmt.Errorf("cannot control a background process without a stable runtime status")
			}
			return false, nil
		case "installing", "starting", "stopping", "restarting", "backoff":
			return false, nil
		case "fatal", "removing":
			return false, fmt.Errorf("unexpected status %s for Forge background process %d", m.Status.ValueString(), m.ID.ValueInt64())
		default:
			_, stable := processRunState(m.Status.ValueString())
			return stable, nil
		}
	})
}

func (r *backgroundProcessResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var m serverBackgroundProcessResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, m.itemPath()); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge background process", err.Error())
	}
}

func (r *backgroundProcessResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// MoveState accepts the original v0 daemon and worker schemas and their
// additive fields. Older states decode absent fields as null.
func (r *serverBackgroundProcessResource) MoveState(ctx context.Context) []resource.StateMover {
	var source resource.SchemaResponse
	r.Schema(ctx, resource.SchemaRequest{}, &source)
	return []resource.StateMover{{
		SourceSchema: &source.Schema,
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if req.SourceSchemaVersion != 0 || !strings.HasSuffix(strings.ToLower(req.SourceProviderAddress), "/kirchdev/laravelforge") {
				return
			}
			if req.SourceTypeName != "laravelforge_worker" && req.SourceTypeName != "laravelforge_daemon" {
				return
			}
			if req.SourceState == nil {
				resp.Diagnostics.AddError("Cannot migrate background process", "The previous worker or daemon state could not be decoded.")
				return
			}
			var m serverBackgroundProcessResourceModel
			resp.Diagnostics.Append(req.SourceState.Get(ctx, &m)...)
			if resp.Diagnostics.HasError() {
				return
			}
			if !validOrgSegment(m.Organization.ValueString()) || m.ServerID.ValueInt64() <= 0 || m.ID.ValueInt64() <= 0 {
				resp.Diagnostics.AddError("Cannot migrate background process", "The source state must include an organization, a server ID and a process ID.")
				return
			}
			m.Type = types.StringValue("backgroundProcesses")
			m.ConfigWO = types.StringNull()
			if req.SourceTypeName == "laravelforge_daemon" && m.Name.IsNull() {
				m.Name = types.StringValue(daemonDefaultName)
			}
			resp.Diagnostics.Append(resp.TargetState.Set(ctx, &m)...)
		},
	}}
}
