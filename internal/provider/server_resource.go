package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithModifyPlan  = (*serverResource)(nil)
	_ resource.Resource                = (*serverResource)(nil)
	_ resource.ResourceWithConfigure   = (*serverResource)(nil)
	_ resource.ResourceWithImportState = (*serverResource)(nil)
)

// NewServerResource returns a new laravelforge_server resource.
func NewServerResource() resource.Resource {
	return &serverResource{}
}

// Forge documents that external providers can take more than ten minutes.
// Keep the longer deadline local to server provisioning.
const serverProvisioningTimeout = 30 * time.Minute

type serverResource struct {
	client           *client.Client
	provisionTimeout time.Duration
}

type serverResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	serverFields
	serverProvisioning
	Tags               types.Set  `tfsdk:"tags"`
	PreserveAtProvider types.Bool `tfsdk:"preserve_at_provider"`
}

func (r *serverResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server"
}

func (r *serverResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Laravel Forge server. Set `ubuntu_version` and the matching provider object for new servers. " +
			"Forge can take [more than ten minutes](https://laravel.com/forge/docs/servers/laravel-vps) to provision external servers. " +
			"The provider waits up to 30 minutes. Import with `organization/id`.\n\n" +
			"**Interrupted creation.** After a valid server ID, a timeout, transport failure or GET returning 408, 429 or 5xx retains the ID with a warning. " +
			"A denied, malformed or conflicting read before the first matching `is_ready = true` response can leave the address unbound, even after earlier provisioning reads. " +
			"Check the original server in Forge and import it if missing from state before retrying. A new apply could order another server.\n\n" +
			"**Settings.** After a ready read, an unsuccessful or unconfirmed settings PUT keeps the ID and reports the affected fields. " +
			"Until refresh confirms readiness and settings, configured values are provisional. Run a fresh plan with refresh enabled. Review any IP or timezone changes before creating dependent resources. " +
			"When Forge returns null for the Ubuntu version, credential ID, PHP version or database type, the resource keeps the last known creation setting.\n\n" +
			"**Removal.** A temporary 404 retains the binding of a provisioning server, including after import. For a stalled server, verify the organization and ID, then review a delete-only plan. " +
			"The provider checks the original server again before deleting it. Avoid `-replace` and `taint` while confirmation is pending. A tainted instance can be replaced without that protection. " +
			"Deletion can destroy the underlying server and its data.\n\n" +
			"**Keeping the machine.** On supported cloud servers, set `preserve_at_provider = true` when creating the server. You cannot enable this option while confirmation of an interrupted creation is pending. " +
			"If the machine must survive, **do not apply a destroy plan** unless you have verified `true` in the saved state for this exact server. " +
			"Use Forge directly only if it explicitly offers removal while retaining the machine. Verify the removal in Forge and the retained machine at the cloud provider before clearing the state binding. " +
			"The option is unavailable for custom servers and Laravel VPS.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the server.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Server name (max 30 characters). Updatable.",
				Required:            true,
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Server type. Choose app, web, loadbalancer, database, cache, worker, meilisearch or openclaw. Changing the type replaces the server.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"cloud_provider": schema.StringAttribute{
				MarkdownDescription: "Underlying server provider (the Forge API field `provider`). Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"ubuntu_version": schema.StringAttribute{
				MarkdownDescription: "Required for creation or replacement. Choose `24.04` or `26.04`. Older servers can retain their existing version.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
			},
			"credential_id": schema.Int64Attribute{
				MarkdownDescription: "ID of the provider credential to provision with. Create-only.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplaceIfConfigured(), int64planmodifier.UseStateForUnknown()},
			},
			"php_version": schema.StringAttribute{
				MarkdownDescription: "PHP version key, such as php85 or php86. Used at creation.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
			},
			"database_type": schema.StringAttribute{
				MarkdownDescription: "Engine key. New servers accept mysql84, mysql9, mariadb1011, mariadb114 and postgres14 through postgres18.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured(), stringplanmodifier.UseStateForUnknown()},
			},
			"ip_address": schema.StringAttribute{
				MarkdownDescription: "Public IP address. Updatable.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"private_ip_address": schema.StringAttribute{
				MarkdownDescription: "Private IP address. Updatable.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"timezone": schema.StringAttribute{
				MarkdownDescription: "Server timezone. Updatable.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},

			"team_id":                   schema.Int64Attribute{Optional: true, MarkdownDescription: "Team to assign at creation. The first value after import establishes a local baseline."},
			"recipe_id":                 schema.Int64Attribute{Optional: true, MarkdownDescription: "Recipe to run during provisioning. The first value after import establishes a local baseline."},
			"database":                  schema.StringAttribute{Optional: true, MarkdownDescription: "Initial database name. Forge does not return this creation setting."},
			"add_key_to_source_control": schema.BoolAttribute{Optional: true, MarkdownDescription: "Allow Forge to add a server key to source control during creation. Defaults to false in this provider."},
			"preserve_at_provider":      schema.BoolAttribute{Optional: true, MarkdownDescription: "Requests removal from Forge while retaining the machine at a supported cloud provider. Set to `true` on creation. You cannot change this option while confirmation of an interrupted creation is pending. If you need the machine, do not apply a destroy plan unless you have verified `true` in saved state. Unavailable for custom servers and Laravel VPS."},
			"tags":                      schema.SetAttribute{Optional: true, Computed: true, ElementType: types.StringType, MarkdownDescription: "Server tag names. An explicit empty set clears all tags. Omit to leave them unmanaged."},
			"ssh_port":                  schema.Int64Attribute{Computed: true, MarkdownDescription: "SSH port."},
			"identifier":                schema.StringAttribute{Computed: true, MarkdownDescription: "Cloud provider identifier."},
			"php_cli_version":           schema.StringAttribute{Computed: true, MarkdownDescription: "Active CLI PHP version."},
			"opcache_status":            schema.StringAttribute{Computed: true, MarkdownDescription: "OPcache status."},
			"db_status":                 schema.StringAttribute{Computed: true, MarkdownDescription: "Database installation status."},
			"redis_status":              schema.StringAttribute{Computed: true, MarkdownDescription: "Redis installation status."},
			"revoked":                   schema.BoolAttribute{Computed: true, MarkdownDescription: "Whether Forge access has been revoked."},
			"updated_at":                schema.StringAttribute{Computed: true, MarkdownDescription: "Last update timestamp."},
			"connection_status":         schema.StringAttribute{Computed: true, MarkdownDescription: "Connection status."},
			"local_public_key":          schema.StringAttribute{Computed: true, MarkdownDescription: "Local public SSH key."},
			"slug":                      schema.StringAttribute{MarkdownDescription: "Server slug.", Computed: true},
			"region":                    schema.StringAttribute{MarkdownDescription: "Region the server runs in.", Computed: true},
			"size":                      schema.StringAttribute{MarkdownDescription: "Server size / plan.", Computed: true},
			"is_ready":                  schema.BoolAttribute{MarkdownDescription: "Whether the server has finished provisioning.", Computed: true},
			"created_at":                schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
	for name := range (serverProvisioning{}).providerOptions() {
		resp.Schema.Attributes[name] = provisioningObject(name)
	}
}

func (r *serverResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func serversPath(org types.String) string {
	return fmt.Sprintf("/api/orgs/%s/servers", url.PathEscape(org.ValueString()))
}

func serverPath(org types.String, id types.Int64) string {
	return fmt.Sprintf("%s/%d", serversPath(org), id.ValueInt64())
}

func (r *serverResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config serverResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.checkServer(&resp.Diagnostics, true)
	if resp.Diagnostics.HasError() {
		return
	}

	body, err := config.createBody()
	if err != nil {
		resp.Diagnostics.AddError("Invalid server configuration", err.Error())
		return
	}
	accepted, err := r.client.CreateResource(ctx, serversPath(config.Organization), body)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge server", err.Error()+". Check Forge before retrying an interrupted request.")
		return
	}
	fields, err := decodeServer(accepted)
	if err != nil {
		resp.Diagnostics.AddError("Forge accepted the server without a valid ID", err.Error()+". Inspect the server in Forge and import it before retrying.")
		return
	}
	state := config
	state.ID = fields.ID
	state.IsReady = types.BoolValue(false)
	timeout := r.provisionTimeout
	if timeout <= 0 {
		timeout = serverProvisioningTimeout
	}
	err = r.client.WaitForTimeout(ctx, timeout, func(waitCtx context.Context) (bool, error) {
		err := r.readInto(waitCtx, &state, true)
		if client.NotFound(err) {
			return false, nil
		}
		return state.IsReady.ValueBool(), err
	})
	var unconfirmed []string
	if err == nil {
		// Only a matching ready GET authorizes the separate settings PUT.
		// Preserve that verified server independently of both responses.
		candidate := state
		unconfirmed, err = r.applySettings(ctx, &candidate, map[string]attr.Value{
			"timezone": config.Timezone, "ip_address": config.IPAddress, "private_ip_address": config.PrivateIPAddress,
		}, false)
		if err == nil {
			state = candidate
		}
	}
	switch {
	case len(unconfirmed) > 0:
		// Terraform requires the configured inputs in the Create response.
		// A fresh read will expose only the remaining in-place changes.
		// Readiness alone cannot distinguish a propagation 404 from deletion.
		if resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(context.WithoutCancel(ctx), pendingCreationKey, []byte(pendingAction))...)
		}
		state.keepProvisioningInputs(config)
		resp.Diagnostics.AddWarning("Forge server settings not confirmed", fmt.Sprintf("Forge confirmed server ID %d in organization %s was ready before the settings PUT. The requested settings for %s could not be confirmed (%s). The verified ID is retained and the configured values in state are provisional. Verify the server identity, settings and permissions in Forge. Run a fresh plan with refresh enabled before applying changes or creating dependent resources. Do not order a second server.", state.ID.ValueInt64(), config.Organization.ValueString(), strings.Join(unconfirmed, ", "), err))
	case client.InterruptedRead(err):
		if resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(context.WithoutCancel(ctx), pendingCreationKey, []byte(pendingInitial))...)
		}
		state.keepProvisioningInputs(config)
		resp.Diagnostics.AddWarning("Forge server confirmation interrupted", fmt.Sprintf("Forge accepted server %d. Confirmation stopped: %s. The server ID is retained. Wait for is_ready to become true in Forge, then run plan and apply again to reconcile IP and timezone settings before creating dependent resources. Do not submit a second server request.", state.ID.ValueInt64(), err))
	case err != nil:
		// Invalid identities, malformed responses and denied reads still fail.
		resp.Diagnostics.AddError("Unable to finish provisioning Forge server", fmt.Sprintf("%s. Forge returned server ID %d. Inspect it in Forge and import %s/%d if it is the intended server before retrying.", strings.TrimSuffix(err.Error(), "."), state.ID.ValueInt64(), config.Organization.ValueString(), state.ID.ValueInt64()))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(context.WithoutCancel(ctx), &state)...)
}

// These create-only attributes can be null even after Forge reports the
// server ready. Keep the last known baseline until a concrete value can
// confirm it or show drift. An import has no baseline to carry forward.
func (m *serverResourceModel) keepCreationBaseline(prior serverResourceModel, pending bool) {
	if (pending || m.CredentialID.IsNull()) && configured(prior.CredentialID) {
		m.CredentialID = prior.CredentialID
	}
	if (pending || m.UbuntuVersion.IsNull()) && configured(prior.UbuntuVersion) {
		m.UbuntuVersion = prior.UbuntuVersion
	}
	if (pending || m.PHPVersion.IsNull()) && configured(prior.PHPVersion) {
		m.PHPVersion = prior.PHPVersion
	}
	if (pending || m.DatabaseType.IsNull()) && configured(prior.DatabaseType) {
		m.DatabaseType = prior.DatabaseType
	}
}

// Preserve configured inputs while Forge reports partial provisioning data.
// A ready read exposes mutable settings so an in-place update can follow.
func (m *serverResourceModel) keepProvisioningInputs(prior serverResourceModel) {
	m.keepCreationBaseline(prior, true)
	if configured(prior.Name) {
		m.Name = prior.Name
	}
	if configured(prior.Type) {
		m.Type = prior.Type
	}
	if configured(prior.CloudProvider) {
		m.CloudProvider = prior.CloudProvider
	}
	if configured(prior.IPAddress) {
		m.IPAddress = prior.IPAddress
	}
	if configured(prior.PrivateIPAddress) {
		m.PrivateIPAddress = prior.PrivateIPAddress
	}
	if configured(prior.Timezone) {
		m.Timezone = prior.Timezone
	}
	if configured(prior.Tags) {
		m.Tags = prior.Tags
	}
}

func (r *serverResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state serverResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	phase := pendingConfirmation(ctx, req, resp)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.readInto(ctx, &state, phase != "")
	if (err != nil || state.IsReady.ValueBool()) && retainPendingRead(ctx, req, resp, types.StringNull(), err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			if configured(state.IsReady) && !state.IsReady.ValueBool() {
				resp.Diagnostics.AddError("Unable to confirm provisioning server", "Forge returned 404 for a server that was still provisioning. Verify the server ID, organization and permissions in Forge, then refresh again. Only if the server is confirmed gone, back up state securely and remove the matching binding.")
				return
			}
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge server", err.Error())
		return
	}
	if !state.IsReady.ValueBool() {
		resp.Diagnostics.AddWarning("Forge server still provisioning", fmt.Sprintf("Forge server ID %d is not ready. The last configured name, IP addresses, timezone and tags can still appear in state. Wait for is_ready and run a fresh plan before updating this server or creating dependent resources.", state.ID.ValueInt64()))
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Terraform can plan without refreshing. An accepted ID alone cannot
// authorize a new write. A complete refresh clears this private marker.
func blockPendingServerWrite(ctx context.Context, private interface {
	GetKey(context.Context, string) ([]byte, diag.Diagnostics)
}, unchanged bool, diags *diag.Diagnostics) bool {
	pending, d := private.GetKey(ctx, pendingCreationKey)
	diags.Append(d...)
	if diags.HasError() || len(pending) == 0 {
		return diags.HasError()
	}
	const detail = "The last server operation has not been confirmed. Values in state may still be provisional. Verify the original server ID in Forge and run a new plan with refresh enabled before changing or deleting this server."
	if unchanged {
		diags.AddWarning("Forge server confirmation pending", detail)
	} else {
		diags.AddError("Forge server confirmation required", detail)
	}
	return true
}

func (r *serverResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	if blockPendingServerWrite(ctx, req.Private, false, &resp.Diagnostics) {
		return
	}
	var plan, state serverResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	plan.checkServer(&resp.Diagnostics, false)
	if resp.Diagnostics.HasError() {
		return
	}
	state.PreserveAtProvider = plan.PreserveAtProvider
	state.serverProvisioning = plan.serverProvisioning
	if fields, err := r.applySettings(ctx, &state, plan.mutableFields(), true); err != nil {
		resp.State = req.State
		if len(fields) > 0 && resp.Private != nil {
			resp.Diagnostics.Append(resp.Private.SetKey(context.WithoutCancel(ctx), pendingCreationKey, []byte(pendingAction))...)
		}
		resp.Diagnostics.AddError("Unable to update Forge server", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Return field names only for unconfirmed settings on an identified server.
// Create can preserve that binding without taint. Update always fails on error.
func (r *serverResource) applySettings(ctx context.Context, state *serverResourceModel, desired map[string]attr.Value, refresh bool) ([]string, error) {
	body, err := changedFields(desired, state.mutableFields())
	if err != nil || len(body) == 0 {
		return nil, err
	}
	if configured(state.IsReady) && !state.IsReady.ValueBool() {
		return nil, fmt.Errorf("server %d is still provisioning. Wait for Forge to report it ready before updating settings", state.ID.ValueInt64())
	}
	// Create has just verified the ready server. A saved update plan can
	// predate changes in Forge, including a change to the very same tags.
	if refresh {
		if err := r.refreshSettings(ctx, state, desired, body); err != nil || len(body) == 0 {
			return nil, err
		}
	}
	fields := slices.Sorted(maps.Keys(body))
	result, err := r.client.UpdateResource(ctx, serverPath(state.Organization, state.ID), body)
	if err != nil {
		if client.RequestFailed(err, http.MethodPut) {
			return fields, fmt.Errorf("settings PUT failed or its outcome is uncertain: %w", err)
		}
		return fields, fmt.Errorf("the settings PUT returned an invalid success response: %w", err)
	}
	if result.ID != "" {
		updated, err := decodeServer(result)
		if err != nil || !updated.ID.Equal(state.ID) {
			return fields, fmt.Errorf("the settings PUT returned an invalid or conflicting server identity")
		}
	}
	if _, sent := body["tags"]; sent {
		// A sparse confirmation must not echo the requested tags.
		state.Tags = types.SetNull(types.StringType)
	}
	if err := r.readInto(ctx, state, true); err != nil {
		var api *client.APIError
		if errors.As(err, &api) && (api.StatusCode == http.StatusUnauthorized || api.StatusCode == http.StatusForbidden) {
			return fields, fmt.Errorf("the settings PUT was accepted but Forge denied read access on the confirmation GET: %w", err)
		}
		if client.RequestFailed(err, http.MethodGet) || client.InterruptedRead(err) {
			return fields, fmt.Errorf("the settings PUT was accepted but the confirmation GET failed: %w", err)
		}
		return fields, fmt.Errorf("the settings PUT was accepted but the confirmation GET returned an invalid or conflicting server response: %w", err)
	}
	if !state.IsReady.ValueBool() {
		return fields, fmt.Errorf("the settings PUT was accepted but the confirmation GET did not return a ready server")
	}
	actual := state.mutableFields()
	remaining := slices.DeleteFunc(fields, func(name string) bool { return desired[name].Equal(actual[name]) })
	if len(remaining) > 0 {
		return remaining, fmt.Errorf("the settings PUT was accepted but Forge still reports different values for %s", strings.Join(remaining, ", "))
	}
	return nil, nil
}

// Verify known settings against both ends of the plan. A field that already
// reached its target needs no write. A third value requires a fresh plan.
func (r *serverResource) refreshSettings(ctx context.Context, state *serverResourceModel, desired map[string]attr.Value, body map[string]any) error {
	current := *state
	if configured(desired["tags"]) {
		// Do not use the normal sparse-read fallback as evidence for a PUT.
		current.Tags = types.SetNull(types.StringType)
	}
	if err := r.readInto(ctx, &current, true); err != nil {
		return fmt.Errorf("unable to verify server settings before PUT: %w", err)
	}
	if !current.IsReady.ValueBool() || !current.Type.Equal(state.Type) || !current.CloudProvider.Equal(state.CloudProvider) {
		return fmt.Errorf("could not confirm the same ready server in Forge. Refresh and verify the server before updating settings")
	}
	if configured(desired["tags"]) && !configured(current.Tags) {
		return fmt.Errorf("incomplete server tags in the Forge response. Refresh and verify the tag names before updating settings")
	}
	prior, actual := state.mutableFields(), current.mutableFields()
	for _, name := range slices.Sorted(maps.Keys(desired)) {
		want := desired[name]
		if !configured(want) {
			continue
		}
		if want.Equal(actual[name]) {
			delete(body, name)
		} else if !prior[name].Equal(actual[name]) {
			return fmt.Errorf("server setting %s changed after planning. Refresh and review a new plan. No settings were written", name)
		}
	}
	*state = current
	return nil
}

// A saved destroy plan can skip refresh or outlive provisioning. Always
// verify the original binding immediately before removing a stalled server.
// Read into a separate model so no preserved input can mask a contradiction.
func (r *serverResource) confirmProvisioningRemoval(ctx context.Context, state serverResourceModel) error {
	if !validOrgSegment(state.Organization.ValueString()) || state.ID.ValueInt64() < 1 {
		return fmt.Errorf("missing organization or server ID in state")
	}
	var current serverResourceModel
	current.Organization, current.ID = state.Organization, state.ID
	if err := r.readInto(ctx, &current, true); err != nil {
		return err
	}
	if current.IsReady.ValueBool() {
		return fmt.Errorf("the server is now ready. Review a new plan with refresh enabled")
	}
	provider, role := current.CloudProvider.ValueString(), current.Type.ValueString()
	if strings.TrimSpace(provider) == "" || strings.TrimSpace(role) == "" {
		return fmt.Errorf("the confirmation is missing the cloud provider or server type")
	}
	if state.CloudProvider.ValueString() != "" && !current.CloudProvider.Equal(state.CloudProvider) ||
		state.Type.ValueString() != "" && !current.Type.Equal(state.Type) {
		return fmt.Errorf("the cloud provider or server type conflicts with the original server")
	}
	if state.PreserveAtProvider.ValueBool() && !supportsServerPreservation(provider) {
		return fmt.Errorf("this server cannot be preserved at the cloud provider")
	}
	return nil
}

func (r *serverResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state serverResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if state.IsReady.Equal(types.BoolValue(false)) {
		if err := r.confirmProvisioningRemoval(ctx, state); err != nil {
			resp.Diagnostics.AddError("Unable to confirm provisioning server for removal", fmt.Sprintf("No deletion was requested for Forge server ID %d (%s). Verify the original organization and server in Forge before retrying.", state.ID.ValueInt64(), strings.TrimSuffix(err.Error(), ".")))
			return
		}
	} else if blockPendingServerWrite(ctx, req.Private, false, &resp.Diagnostics) {
		return
	}
	itemPath := serverPath(state.Organization, state.ID)
	if state.PreserveAtProvider.ValueBool() {
		if !supportsServerPreservation(state.CloudProvider.ValueString()) {
			resp.Diagnostics.AddError("Cannot preserve Forge server", "Forge does not support preserving this server at the cloud provider. No deletion was requested.")
			return
		}
		itemPath += "?preserve_at_provider=true"
	}
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge server", err.Error())
	}
}

func (r *serverResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "id")
}

func (r *serverResource) readInto(ctx context.Context, m *serverResourceModel, confirming bool) error {
	item, err := r.client.GetResource(ctx, serverPath(m.Organization, m.ID)+"?include=tags")
	if err != nil {
		return err
	}
	fields, err := decodeServer(item)
	if err != nil {
		return err
	}
	if !fields.ID.Equal(m.ID) {
		return fmt.Errorf("unexpected server identifier in Forge response")
	}
	if confirming {
		// An omitted readiness flag is not an explicit false. A configured
		// address may be null in Forge but a missing key cannot confirm it.
		var proof struct {
			ID               int64           `json:"id"`
			Ready            *bool           `json:"is_ready"`
			IPAddress        json.RawMessage `json:"ip_address"`
			PrivateIPAddress json.RawMessage `json:"private_ip_address"`
		}
		if err := item.Decode(&proof); err != nil {
			return err
		}
		if item.Type != "servers" || proof.ID != m.ID.ValueInt64() || proof.Ready == nil {
			return fmt.Errorf("incomplete server confirmation in Forge response: expected server type, matching identifier and readiness")
		}
		if *proof.Ready && (configured(m.Timezone) && fields.Timezone.ValueString() == "" ||
			configured(m.IPAddress) && len(proof.IPAddress) == 0 ||
			configured(m.PrivateIPAddress) && len(proof.PrivateIPAddress) == 0) {
			return fmt.Errorf("incomplete server settings in Forge confirmation response")
		}
	}
	if fields.IsReady.ValueBool() && (fields.Name.ValueString() == "" || fields.Type.ValueString() == "" || fields.CloudProvider.ValueString() == "") {
		return fmt.Errorf("incomplete ready server in Forge response: expected name, type and provider")
	}
	tags, err := tagSet(ctx, item, m.Tags)
	if err != nil {
		return err
	}
	prior := *m
	m.serverFields = fields
	m.Tags = tags
	if !fields.IsReady.ValueBool() {
		m.keepProvisioningInputs(prior)
	} else {
		m.keepCreationBaseline(prior, false)
	}
	return nil
}
