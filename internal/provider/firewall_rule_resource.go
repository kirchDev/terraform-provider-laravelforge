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

// Firewall rules support create, read and delete only — the API exposes no
// PUT/PATCH (verified: the item route's "Supported methods" are GET, DELETE,
// and the OpenAPI spec has no update operation). Every settable attribute is
// therefore RequiresReplace and Update is a no-op that just re-reads.

var (
	_ resource.Resource                   = (*firewallRuleResource)(nil)
	_ resource.ResourceWithConfigure      = (*firewallRuleResource)(nil)
	_ resource.ResourceWithImportState    = (*firewallRuleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*firewallRuleResource)(nil)
)

// NewFirewallRuleResource returns a new laravelforge_firewall_rule resource.
func NewFirewallRuleResource() resource.Resource {
	return &firewallRuleResource{}
}

type firewallRuleResource struct {
	client *client.Client
}

type firewallRuleResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Port         types.String `tfsdk:"port"`
	Type         types.String `tfsdk:"type"`
	IPAddress    types.String `tfsdk:"ip_address"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *firewallRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_firewall_rule"
}

func (r *firewallRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a firewall rule on a Laravel Forge server. Changes replace the rule. Import as `organization/server_id/firewall_rule_id`. Keep the SSH access required by Forge in place.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server to create the firewall rule on.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the firewall rule.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Name of the firewall rule.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"type": schema.StringAttribute{
				MarkdownDescription: "Rule type (`allow` or `deny`).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"port": schema.StringAttribute{
				MarkdownDescription: "Port or port range, for example `443` or `8000:8010`.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"ip_address": schema.StringAttribute{
				MarkdownDescription: "IP address, subnet or comma-separated list of addresses the rule applies to.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace(), stringplanmodifier.UseStateForUnknown()},
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Provisioning status of the rule.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last-update timestamp.", Computed: true},
		},
	}
}

func (r *firewallRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config firewallRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !config.Type.IsUnknown() && config.Type.ValueString() != "allow" && config.Type.ValueString() != "deny" {
		resp.Diagnostics.AddAttributeError(path.Root("type"), "Invalid firewall rule type", "Choose allow or deny.")
	}
	if !config.Name.IsUnknown() && (strings.TrimSpace(config.Name.ValueString()) == "" || utf8.RuneCountInString(config.Name.ValueString()) > 50) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid firewall rule name", "Use a nonempty name of up to 50 characters.")
	}
}

func firewallAddresses(address string) []string {
	addresses := strings.Split(address, ",")
	for i, part := range addresses {
		addresses[i] = strings.TrimSpace(part)
	}
	slices.Sort(addresses)
	return addresses
}

func (r *firewallRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *firewallRuleResource) basePath(m *firewallRuleResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/firewall-rules", url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64())
}

func (r *firewallRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan firewallRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"name": plan.Name.ValueString(),
		"type": plan.Type.ValueString(),
	}
	if !plan.Port.IsNull() && !plan.Port.IsUnknown() {
		body["port"] = plan.Port.ValueString()
	}
	if !plan.IPAddress.IsNull() && !plan.IPAddress.IsUnknown() {
		body["ip_address"] = plan.IPAddress.ValueString()
	}

	idStr, err := r.client.CreateAndFind(ctx, r.basePath(&plan), body, func(item client.RawResource) (bool, error) {
		var rule firewallRuleAttributes
		if err := item.Decode(&rule); err != nil {
			return false, err
		}
		return rule.Name == plan.Name.ValueString() && rule.Type == plan.Type.ValueString() &&
			types.StringPointerValue(rule.Port).ValueString() == plan.Port.ValueString() &&
			slices.Equal(firewallAddresses(types.StringPointerValue(rule.IPAddress).ValueString()), firewallAddresses(plan.IPAddress.ValueString())), nil
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge firewall rule", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected firewall rule ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := waitForServerItem(ctx, r.client, &plan.Status, func() error { return r.readInto(ctx, &plan) }); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.AddError("Unable to read firewall rule after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state firewallRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "" && state.Type.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge firewall rule", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update should never run: every settable attribute is RequiresReplace and the
// API has no update endpoint. It is implemented (the framework requires it) to
// just re-read and persist the plan.
func (r *firewallRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan firewallRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.readInto(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to read firewall rule", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *firewallRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state firewallRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge firewall rule", err.Error())
	}
}

// ImportState accepts "organization/server_id/firewall_rule_id".
func (r *firewallRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}

// readInto GETs the firewall rule identified by m and fills the
// computed/optional fields. Single-rule reads are server-scoped (per the
// resource's links.self).
func (r *firewallRuleResource) readInto(ctx context.Context, m *firewallRuleResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a firewallRuleAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "rules"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Port = types.StringPointerValue(a.Port)
	m.Type = types.StringValue(a.Type)
	if m.IPAddress.IsNull() || m.IPAddress.IsUnknown() || !slices.Equal(firewallAddresses(m.IPAddress.ValueString()), firewallAddresses(types.StringPointerValue(a.IPAddress).ValueString())) {
		m.IPAddress = types.StringPointerValue(a.IPAddress)
	}
	m.Status = types.StringPointerValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
