package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/objectplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Provisioning options are returned neither by an individual read nor by
// server archives. Keep the requested values separate from serverFields.
type serverProvisioning struct {
	TeamID                types.Int64  `tfsdk:"team_id"`
	RecipeID              types.Int64  `tfsdk:"recipe_id"`
	Database              types.String `tfsdk:"database"`
	AddKeyToSourceControl types.Bool   `tfsdk:"add_key_to_source_control"`
	AWS                   types.Object `tfsdk:"aws"`
	Ocean2                types.Object `tfsdk:"ocean2"`
	Hetzner               types.Object `tfsdk:"hetzner"`
	Vultr                 types.Object `tfsdk:"vultr"`
	Akamai                types.Object `tfsdk:"akamai"`
	Laravel               types.Object `tfsdk:"laravel"`
	Custom                types.Object `tfsdk:"custom"`
}

func provisioningObject(name string) schema.SingleNestedAttribute {
	fields := map[string]schema.Attribute{
		"region_id": schema.StringAttribute{Required: true, MarkdownDescription: "Region identifier from the cloud provider."},
		"size_id":   schema.StringAttribute{Required: true, MarkdownDescription: "Server size identifier from the cloud provider."},
	}
	switch name {
	case "aws":
		fields["subnet_uuid"] = schema.StringAttribute{Optional: true, MarkdownDescription: "AWS subnet UUID."}
		fields["disk_size"] = schema.Int64Attribute{Optional: true, MarkdownDescription: "Disk size from 20 through 2000."}
	case "hetzner":
		fields["network_id"] = schema.Int64Attribute{Required: true, MarkdownDescription: "Numeric ID of the required Hetzner private network."}
		fields["enable_daily_backups"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Enable daily backups with Hetzner."}
	case "vultr":
		fields["network_id"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Vultr private network UUID."}
	case "custom":
		fields = map[string]schema.Attribute{
			"ip_address":         schema.StringAttribute{Required: true, MarkdownDescription: "Public IP address used for provisioning."},
			"private_ip_address": schema.StringAttribute{Optional: true, MarkdownDescription: "Private IP address."},
			"ssh_port":           schema.Int64Attribute{Required: true, MarkdownDescription: "SSH port for the custom server."},
			"behind_nat":         schema.BoolAttribute{Optional: true, MarkdownDescription: "Whether the server is behind a NAT gateway."},
			"nat_ssh_port":       schema.Int64Attribute{Optional: true, MarkdownDescription: "External SSH port at the NAT gateway."},
		}
	}
	if name == "aws" || name == "ocean2" || name == "laravel" {
		fields["vpc_uuid"] = schema.StringAttribute{Optional: true, MarkdownDescription: "Private network UUID."}
	}
	if name == "ocean2" || name == "hetzner" {
		fields["enable_weekly_backups"] = schema.BoolAttribute{Optional: true, MarkdownDescription: "Enable weekly backups with the cloud provider."}
	}
	return schema.SingleNestedAttribute{
		MarkdownDescription: "Provisioning options for the " + name + " provider. Required when creating a server with this provider. Forge omits these options on import.",
		Attributes:          fields, Optional: true,
		PlanModifiers: []planmodifier.Object{
			objectplanmodifier.RequiresReplaceIf(func(_ context.Context, req planmodifier.ObjectRequest, resp *objectplanmodifier.RequiresReplaceIfFuncResponse) {
				// The first explicit object after import or an upgrade establishes
				// the provisioning baseline. Do not reprovision an existing VPS.
				resp.RequiresReplace = configured(req.StateValue) && !req.ConfigValue.IsNull()
				if req.StateValue.IsNull() && configured(req.ConfigValue) {
					resp.Diagnostics.AddAttributeWarning(req.Path, "Recording provisioning options for future replacement", "Forge does not expose the original settings. This first configuration records them locally and leaves the existing server unchanged.")
				}
			}, "Changing recorded provisioning settings replaces the server.", "Changing recorded provisioning settings replaces the server."),
		},
	}
}

func (m serverProvisioning) providerOptions() map[string]types.Object {
	return map[string]types.Object{
		"aws": m.AWS, "ocean2": m.Ocean2, "hetzner": m.Hetzner, "vultr": m.Vultr, "akamai": m.Akamai, "laravel": m.Laravel, "custom": m.Custom,
	}
}

func (m serverResourceModel) createFields() map[string]attr.Value {
	fields := map[string]attr.Value{
		"provider": m.CloudProvider, "type": m.Type, "ubuntu_version": m.UbuntuVersion,
		"php_version": m.PHPVersion, "database_type": m.DatabaseType, "credential_id": m.CredentialID,
		"team_id": m.TeamID, "recipe_id": m.RecipeID, "database": m.Database,
		"add_key_to_source_control": m.AddKeyToSourceControl,
	}
	for name, obj := range m.providerOptions() {
		fields[name] = obj
	}
	return fields
}

func (m serverResourceModel) createBody() (map[string]any, error) {
	fields := m.createFields()
	fields["name"] = m.Name
	fields["tags"] = m.Tags
	// Forge defaults this to true. Adding a key to another service must be
	// an explicit decision, including for a freshly replaced server.
	if m.AddKeyToSourceControl.IsNull() {
		fields["add_key_to_source_control"] = types.BoolValue(false)
	}
	return requestFields(fields)
}

func (m serverResourceModel) mutableFields() map[string]attr.Value {
	return map[string]attr.Value{
		"name": m.Name, "ip_address": m.IPAddress, "private_ip_address": m.PrivateIPAddress, "timezone": m.Timezone, "tags": m.Tags,
	}
}

func supportsServerPreservation(provider string) bool {
	return provider != "custom" && provider != "laravel"
}

func (m serverResourceModel) checkServer(d *diag.Diagnostics, creating bool) {
	provider := m.CloudProvider.ValueString()
	if m.PreserveAtProvider.ValueBool() && !supportsServerPreservation(provider) {
		d.AddAttributeError(path.Root("preserve_at_provider"), "Unsupported server preservation", "Forge does not support this option for custom servers or Laravel VPS. Deleting a Laravel VPS always destroys its infrastructure.")
	}
	if configured(m.Name) && (strings.TrimSpace(m.Name.ValueString()) == "" || utf8.RuneCountInString(m.Name.ValueString()) > 30) {
		d.AddAttributeError(path.Root("name"), "Invalid server name", "Choose a nonempty name of at most 30 characters.")
	}
	options := m.providerOptions()
	for name, obj := range options {
		if !configured(obj) {
			continue
		}
		if configured(m.CloudProvider) && name != provider {
			d.AddAttributeError(path.Root(name), "Mismatched server options", "Only configure the object matching cloud_provider.")
		}
		for field, v := range obj.Attributes() {
			switch value := v.(type) {
			case types.String:
				if configured(value) && strings.TrimSpace(value.ValueString()) == "" {
					d.AddAttributeError(path.Root(name).AtName(field), "Empty provisioning option", "Provide a nonempty value or omit an optional attribute.")
				}
			case types.Int64:
				if !configured(value) {
					continue
				}
				n := value.ValueInt64()
				if field == "disk_size" && (n < 20 || n > 2000) {
					d.AddAttributeError(path.Root(name).AtName(field), "Invalid AWS disk size", "The disk size must be from 20 through 2000.")
				}
				if slices.Contains([]string{"ssh_port", "nat_ssh_port"}, field) && (n < 1 || n > 65535) {
					d.AddAttributeError(path.Root(name).AtName(field), "Invalid SSH port", "The port must be from 1 through 65535.")
				}
				if field == "network_id" && n < 1 {
					d.AddAttributeError(path.Root(name).AtName(field), "Invalid network ID", "Use a positive Hetzner network ID.")
				}
			}
		}
	}
	if !creating {
		return
	}
	if m.UbuntuVersion.IsNull() {
		d.AddAttributeError(path.Root("ubuntu_version"), "Ubuntu version required for new servers", "Choose 24.04 or 26.04 when creating or replacing a server. Existing and imported servers can keep their previous version.")
	}
	enumDiagnostic(d, "ubuntu_version", m.UbuntuVersion, "24.04", "26.04")
	enumDiagnostic(d, "type", m.Type, "app", "web", "loadbalancer", "database", "cache", "worker", "meilisearch", "openclaw")
	enumDiagnostic(d, "database_type", m.DatabaseType, "mysql84", "mysql9", "mariadb1011", "mariadb114", "postgres14", "postgres15", "postgres16", "postgres17", "postgres18")
	checkPHPVersion(d, m.PHPVersion)
	if obj, ok := options[provider]; ok && obj.IsNull() {
		d.AddAttributeError(path.Root(provider), "Missing provider configuration", fmt.Sprintf("Configure %s to create or replace this server.", provider))
	}
}

func (r *serverResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	// A stalled server may never become ready. Only a pure removal can
	// proceed without readiness. Delete verifies the binding again at apply.
	if req.Plan.Raw.IsNull() && !req.State.Raw.IsNull() {
		var ready types.Bool
		resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("is_ready"), &ready)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if ready.Equal(types.BoolValue(false)) {
			resp.Diagnostics.AddWarning("Removing a provisioning Forge server", "Forge has not reported this server ready. Verify the organization and server ID before applying this removal. The provider will check the original server again before deleting it.")
			return
		}
	}
	// On explicit replacement Core plans creation again with a null
	// prior state but still supplies the previous private marker. This
	// is the last chance to stop create_before_destroy before Create.
	if blockPendingServerWrite(ctx, req.Private, req.Plan.Raw.Equal(req.State.Raw), &resp.Diagnostics) {
		return
	}
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, prior serverResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	creating := req.State.Raw.IsNull()
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !creating {
		creating = configured(config.Organization) && !config.Organization.Equal(prior.Organization)
		old := prior.createFields()
		for name, value := range config.createFields() {
			if !configured(value) || value.Equal(old[name]) {
				continue
			}
			if _, ok := config.providerOptions()[name]; ok && old[name].IsNull() {
				continue
			}
			switch name {
			case "team_id", "recipe_id", "database", "add_key_to_source_control":
				if old[name].IsNull() {
					resp.Diagnostics.AddAttributeWarning(path.Root(name), "Recording a creation setting", "Forge cannot read back this setting. The first value becomes the baseline for future creation and does not change the existing server.")
					continue
				}
				resp.RequiresReplace.Append(path.Root(name))
			}
			creating = true
		}
	}
	config.checkServer(&resp.Diagnostics, creating)
}
