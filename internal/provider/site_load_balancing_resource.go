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
	_ resource.Resource                   = (*siteLoadBalancingResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteLoadBalancingResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*siteLoadBalancingResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteLoadBalancingResource)(nil)
	_ resource.ResourceWithImportState    = (*siteLoadBalancingResource)(nil)
)

// NewSiteLoadBalancingResource returns a new laravelforge_site_load_balancing resource.
func NewSiteLoadBalancingResource() resource.Resource {
	return &siteLoadBalancingResource{}
}

type siteLoadBalancingResource struct {
	client *client.Client
}

type siteLoadBalancingResourceModel struct {
	Organization                    types.String `tfsdk:"organization"`
	ServerID                        types.Int64  `tfsdk:"server_id"`
	SiteID                          types.Int64  `tfsdk:"site_id"`
	BalancerMethod                  types.String `tfsdk:"balancer_method"`
	BalancerKeepaliveMaxConnections types.Int64  `tfsdk:"balancer_keepalive_max_connections"`
	Balancing                       types.List   `tfsdk:"balancing"`
	NodeCount                       types.Int64  `tfsdk:"node_count"`
}

func (r *siteLoadBalancingResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_load_balancing"
}

func (r *siteLoadBalancingResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages traffic distribution for a Laravel Forge balancer site. Import with `organization/server_id/site_id`. Forge returns the nodes, but does not return the method or keepalive limit. Retain those settings in configuration after import. Destroy leaves the balancer in place.",
		Attributes: map[string]schema.Attribute{
			"balancing": schema.ListNestedAttribute{
				MarkdownDescription: "Backend nodes. Specify at least one node. If omitted, the provider reads and preserves the current nodes before each write.",
				Optional:            true, Computed: true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":        schema.StringAttribute{MarkdownDescription: "Forge node ID.", Computed: true},
					"server_id": schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the backend server.", Required: true},
					"weight":    schema.Int64Attribute{MarkdownDescription: "Relative traffic weight, at least one.", Required: true},
					"port":      schema.Int64Attribute{MarkdownDescription: "Backend port from 1 to 65535.", Optional: true, Computed: true},
					"backup":    schema.BoolAttribute{MarkdownDescription: "Use this node only when primary nodes are unavailable.", Optional: true, Computed: true},
					"down":      schema.BoolAttribute{MarkdownDescription: "Pause traffic to this node.", Optional: true, Computed: true},
				}},
			},
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server that owns the balancer site.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the balancer site.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"node_count": schema.Int64Attribute{MarkdownDescription: "Number of backend nodes.", Computed: true},
			"balancer_method": schema.StringAttribute{
				MarkdownDescription: "Load-balancing method. One of `round_robin`, `least_conn`, `ip_hash`.",
				Required:            true,
			},
			"balancer_keepalive_max_connections": schema.Int64Attribute{
				MarkdownDescription: "Maximum number of keepalive connections (0-256).",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *siteLoadBalancingResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteLoadBalancingResource) singletonPath(m *siteLoadBalancingResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/load-balancing-nodes"
}

func (r *siteLoadBalancingResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg siteLoadBalancingResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.BalancerMethod.IsUnknown() {
		switch cfg.BalancerMethod.ValueString() {
		case "round_robin", "least_conn", "ip_hash":
		default:
			resp.Diagnostics.AddAttributeError(path.Root("balancer_method"), "Invalid balancing method", "Use round_robin, least_conn or ip_hash.")
		}
	}
	if n := cfg.BalancerKeepaliveMaxConnections.ValueInt64(); n < 0 || n > 256 {
		resp.Diagnostics.AddAttributeError(path.Root("balancer_keepalive_max_connections"), "Invalid keepalive limit", "Specify between 0 and 256 connections.")
	}
	if _, err := plannedBalancingNodes(ctx, cfg.Balancing); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("balancing"), "Invalid balancing configuration", err.Error())
	}
}

// Core can propose null for an omitted list with required children, marking
// the list and other computed fields unknown on every plan. Reuse the refresh
// only when the owner and all configured settings still match. A real update
// must leave the nodes unknown so put can preserve changes made after planning.
func (m siteLoadBalancingResourceModel) unchangedWithOmittedNodes(prior siteLoadBalancingResourceModel) bool {
	return m.Balancing.IsNull() && !prior.Balancing.IsNull() &&
		m.BalancerMethod.Equal(prior.BalancerMethod) &&
		(m.BalancerKeepaliveMaxConnections.IsNull() || m.BalancerKeepaliveMaxConnections.Equal(prior.BalancerKeepaliveMaxConnections))
}

func (r *siteLoadBalancingResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() || !req.Config.Raw.IsFullyKnown() {
		return
	}
	var cfg, prior siteLoadBalancingResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if cfg.Organization.Equal(prior.Organization) && cfg.ServerID.Equal(prior.ServerID) &&
		cfg.SiteID.Equal(prior.SiteID) && cfg.unchangedWithOmittedNodes(prior) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
}

func (m *siteLoadBalancingResourceModel) setNodes(ctx context.Context, nodes []siteLoadBalancingNode) error {
	value, diags := types.ListValueFrom(ctx, siteLoadBalancingNodeType, nodes)
	if diags.HasError() {
		return fmt.Errorf("unable to convert load-balancing nodes to state")
	}
	m.Balancing = value
	m.NodeCount = types.Int64Value(int64(len(nodes)))
	return nil
}

func (r *siteLoadBalancingResource) put(ctx context.Context, m *siteLoadBalancingResourceModel) error {
	nodes, err := plannedBalancingNodes(ctx, m.Balancing)
	if err != nil {
		return err
	}
	if !configured(m.Balancing) {
		// The unconfigured, non-ignored list remains unknown in the plan.
		// Never submit an empty or partial replacement.
		nodes, err = fetchBalancingNodes(ctx, r.client, r.singletonPath(m), true)
		if err != nil {
			return err
		}
		if len(nodes) == 0 {
			return fmt.Errorf("set balancing to at least one node because the site has no existing backends")
		}
	}
	return r.writeNodes(ctx, m, nodes)
}

func (r *siteLoadBalancingResource) writeNodes(ctx context.Context, m *siteLoadBalancingResourceModel, nodes []siteLoadBalancingNode) error {
	if configured(m.Balancing) && len(nodes) != len(m.Balancing.Elements()) {
		return fmt.Errorf("all balancing nodes must be known before applying the configuration")
	}
	endpoint := r.singletonPath(m)
	balancing := make([]map[string]any, 0, len(nodes))
	for _, n := range nodes {
		if n.ServerID.IsUnknown() || n.Weight.IsUnknown() {
			return fmt.Errorf("each node needs a known server_id and weight")
		}
		balancing = append(balancing, n.body())
	}
	body := map[string]any{"balancer_method": m.BalancerMethod.ValueString(), "balancing": balancing}
	if m.BalancerKeepaliveMaxConnections.IsUnknown() {
		m.BalancerKeepaliveMaxConnections = types.Int64Null()
	}
	if !m.BalancerKeepaliveMaxConnections.IsNull() {
		body["balancer_keepalive_max_connections"] = m.BalancerKeepaliveMaxConnections.ValueInt64()
	}
	if _, err := r.client.Write(ctx, "PUT", endpoint, body, nil); err != nil {
		return err
	}
	var confirmed []siteLoadBalancingNode
	if err := r.client.WaitFor(ctx, func() (bool, error) {
		actual, err := fetchBalancingNodes(ctx, r.client, endpoint, true)
		if err != nil {
			return false, err
		}
		if !alignBalancingNodes(actual, nodes) {
			return false, nil
		}
		if configured(m.Balancing) {
			for i, n := range nodes {
				if configured(n.ID) && !n.ID.Equal(actual[i].ID) {
					return false, fmt.Errorf("the load-balancing node ID returned by Forge differs from the plan")
				}
			}
		}
		confirmed = actual
		return true, nil
	}); err != nil {
		return fmt.Errorf("could not confirm the requested nodes after Forge accepted the load-balancing PUT. "+
			"The change may already be in effect. Run a fresh plan with refresh enabled and review the nodes in Forge before applying again.\n\n%w", err)
	}
	return m.setNodes(ctx, confirmed)
}

func (r *siteLoadBalancingResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteLoadBalancingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	// Optional computed fields can carry values from a different list
	// position. Take only the explicitly requested node settings.
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("balancing"), &plan.Balancing)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.put(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to create Forge load-balancing nodes", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteLoadBalancingResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteLoadBalancingResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	nodes, err := readBalancingNodes(ctx, r.client, r.singletonPath(&state))
	if client.NotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge load-balancing nodes", err.Error())
		return
	}
	var previous []siteLoadBalancingNode
	if !state.Balancing.IsNull() {
		resp.Diagnostics.Append(state.Balancing.ElementsAs(ctx, &previous, false)...)
		if resp.Diagnostics.HasError() {
			return
		}
		alignBalancingNodes(nodes, previous)
	}
	if err := state.setNodes(ctx, nodes); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge load-balancing nodes", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteLoadBalancingResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteLoadBalancingResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.updateNodes(ctx, &plan, prior, req.Config, resp); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge load-balancing nodes", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete is a no-op: the node set has no own destroy endpoint; it lives with the
// balancer site, which is removed by deleting the site resource itself.
func (r *siteLoadBalancingResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id/site_id".
func (r *siteLoadBalancingResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
