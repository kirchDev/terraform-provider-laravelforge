package provider

import (
	"context"
	"fmt"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/attr"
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
	_ resource.ResourceWithConfigure   = (*loadBalancerSiteResource)(nil)
	_ resource.ResourceWithModifyPlan  = (*loadBalancerSiteResource)(nil)
	_ resource.ResourceWithImportState = (*loadBalancerSiteResource)(nil)
)

// NewLoadBalancerSiteResource owns the site itself, including its creation.
func NewLoadBalancerSiteResource() resource.Resource { return &loadBalancerSiteResource{} }

type loadBalancerSiteResource struct{ client *client.Client }
type loadBalancerSiteModel struct {
	Organization                    types.String `tfsdk:"organization"`
	ServerID                        types.Int64  `tfsdk:"server_id"`
	ID                              types.Int64  `tfsdk:"id"`
	Domain                          types.String `tfsdk:"domain"`
	AllowWildcardSubdomains         types.Bool   `tfsdk:"allow_wildcard_subdomains"`
	Status                          types.String `tfsdk:"status"`
	URL                             types.String `tfsdk:"url"`
	BalancerMethod                  types.String `tfsdk:"balancer_method"`
	BalancerKeepaliveMaxConnections types.Int64  `tfsdk:"balancer_keepalive_max_connections"`
	Balancing                       types.List   `tfsdk:"balancing"`
	NodeCount                       types.Int64  `tfsdk:"node_count"`
}

func (r *loadBalancerSiteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_load_balancer_site"
}

func (r *loadBalancerSiteResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	// Reuse exactly the same node schema as site_load_balancing. The Forge
	// create endpoint allows the method to be omitted. Its PUT requires it.
	var settings resource.SchemaResponse
	(&siteLoadBalancingResource{}).Schema(ctx, req, &settings)
	attrs := settings.Schema.Attributes
	resp.Schema = schema.Schema{
		MarkdownDescription: "Creates a site on a load balancer. Destroy deletes the entire site. Use site_load_balancing instead to manage only an existing site's backend settings. Avoid managing the same nodes in both resources. Import with organization/server_id/site_id. The method and keepalive limit are absent from Forge reads.",
		Attributes: map[string]schema.Attribute{
			"organization": attrs["organization"], "server_id": attrs["server_id"],
			"id":                                 schema.Int64Attribute{Computed: true, MarkdownDescription: "Balancer site ID.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"domain":                             schema.StringAttribute{Required: true, MarkdownDescription: "Site domain. Changing it replaces the site.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"allow_wildcard_subdomains":          schema.BoolAttribute{Optional: true, Computed: true, MarkdownDescription: "Allow wildcard subdomains at creation.", PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured()}},
			"status":                             schema.StringAttribute{Computed: true, MarkdownDescription: "Site status."},
			"url":                                schema.StringAttribute{Computed: true, MarkdownDescription: "Site URL."},
			"balancer_method":                    schema.StringAttribute{Optional: true, MarkdownDescription: "Choose round_robin, least_conn or ip_hash. Set this before updating backend settings."},
			"balancer_keepalive_max_connections": attrs["balancer_keepalive_max_connections"],
			"balancing":                          attrs["balancing"], "node_count": attrs["node_count"],
		},
	}
}

func (r *loadBalancerSiteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (m loadBalancerSiteModel) settings() siteLoadBalancingResourceModel {
	return siteLoadBalancingResourceModel{
		Organization: m.Organization, ServerID: m.ServerID, SiteID: m.ID,
		BalancerMethod: m.BalancerMethod, BalancerKeepaliveMaxConnections: m.BalancerKeepaliveMaxConnections,
		Balancing: m.Balancing, NodeCount: m.NodeCount,
	}
}

func (r *loadBalancerSiteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var cfg, prior loadBalancerSiteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	enumDiagnostic(&resp.Diagnostics, "balancer_method", cfg.BalancerMethod, "round_robin", "least_conn", "ip_hash")
	if n := cfg.BalancerKeepaliveMaxConnections.ValueInt64(); n < 0 || n > 256 {
		resp.Diagnostics.AddAttributeError(path.Root("balancer_keepalive_max_connections"), "Invalid keepalive limit", "Specify between 0 and 256 connections.")
	}
	wanted, err := plannedBalancingNodes(ctx, cfg.Balancing)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("balancing"), "Invalid load balancing configuration", err.Error())
		return
	}
	if req.State.Raw.IsNull() || !cfg.Domain.Equal(prior.Domain) || !cfg.ServerID.Equal(prior.ServerID) || !cfg.Organization.Equal(prior.Organization) {
		return
	}
	if req.Config.Raw.IsFullyKnown() && cfg.settings().unchangedWithOmittedNodes(prior.settings()) &&
		(cfg.AllowWildcardSubdomains.IsNull() || cfg.AllowWildcardSubdomains.Equal(prior.AllowWildcardSubdomains)) {
		resp.Plan.Raw = req.State.Raw.Copy()
	}
	if !cfg.BalancerMethod.IsNull() {
		return
	}
	// The API supplies node IDs, ports and defaults that are absent from
	// configuration. Compare only the settings an operator actually provided.
	var actual []siteLoadBalancingNode
	if len(prior.Balancing.Elements()) > 0 {
		actual, err = plannedBalancingNodes(ctx, prior.Balancing)
		if err != nil {
			resp.Diagnostics.AddError("Invalid stored load balancing configuration", err.Error())
			return
		}
	}
	nodesChanged := configured(cfg.Balancing) && !alignBalancingNodes(actual, wanted)
	keepaliveChanged := configured(cfg.BalancerKeepaliveMaxConnections) && !cfg.BalancerKeepaliveMaxConnections.Equal(prior.BalancerKeepaliveMaxConnections)
	if nodesChanged || keepaliveChanged {
		resp.Diagnostics.AddAttributeError(path.Root("balancer_method"), "Balancing method required", "Set balancer_method before updating nodes or keepalive. Forge cannot read the existing method.")
	}
}

func (r *loadBalancerSiteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config loadBalancerSiteModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	nodes, err := plannedBalancingNodes(ctx, config.Balancing)
	if err != nil {
		resp.Diagnostics.AddError("Invalid load balancing configuration", err.Error())
		return
	}
	body, err := requestFields(map[string]attr.Value{"domain": config.Domain, "allow_wildcard_subdomains": config.AllowWildcardSubdomains, "balancer_method": config.BalancerMethod, "balancer_keepalive_max_connections": config.BalancerKeepaliveMaxConnections})
	if err != nil {
		resp.Diagnostics.AddError("Invalid site configuration", err.Error())
		return
	}
	if configured(config.Balancing) {
		payload := make([]map[string]any, len(nodes))
		for i, node := range nodes {
			payload[i] = node.body()
		}
		body["balancing"] = payload
	}
	rawID, err := r.client.Write(ctx, http.MethodPost, serverPath(config.Organization, config.ServerID)+"/sites/balancer", body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create balancer site", err.Error())
		return
	}
	id, err := orgNumericID(rawID)
	if err != nil {
		resp.Diagnostics.AddError("Missing balancer site ID", "Forge accepted the site. Inspect it and import the site before retrying.")
		return
	}
	config.ID = types.Int64Value(id)
	err = r.client.WaitFor(ctx, func() (bool, error) {
		ready, err := r.readInto(ctx, &config, nodes, true)
		if client.NotFound(err) {
			return false, nil
		}
		return ready, err
	})
	if retainAcceptedCreate(ctx, req, resp, config.ID, config.Status, err, "Check the balancing nodes after installation.") {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
	if err != nil {
		resp.Diagnostics.AddError("Unable to confirm balancer site creation", err.Error())
	}
}

func (r *loadBalancerSiteResource) readInto(ctx context.Context, m *loadBalancerSiteModel, want []siteLoadBalancingNode, wait bool) (bool, error) {
	a, _, _, err := readSite(ctx, r.client, m.Organization, m.ServerID, m.ID, false)
	if err != nil {
		return false, err
	}
	m.Domain = types.StringPointerValue(a.Name)
	m.AllowWildcardSubdomains = types.BoolPointerValue(a.Wildcards)
	m.Status = types.StringPointerValue(a.Status)
	m.URL = types.StringPointerValue(a.URL)
	// A site that is still installing or has failed can lack a backend
	// endpoint. Keep its known nodes and let Read expose the site status
	// so an unavailable secondary endpoint cannot block removal.
	if ready, err := siteReady(m.Status.ValueString()); !ready {
		if wait {
			return false, err
		}
		return false, nil
	}
	nodes, err := readBalancingNodes(ctx, r.client, siteWritePath(m.Organization, m.ServerID, m.ID)+"/load-balancing-nodes")
	if err != nil {
		if client.NotFound(err) {
			if wait {
				return false, nil
			}
			return false, fmt.Errorf("could not read backends for an existing balancer site")
		}
		return false, fmt.Errorf("read site backends: %w", err)
	}
	if !alignBalancingNodes(nodes, want) && wait && want != nil {
		return false, nil
	}
	settings := m.settings()
	if err := settings.setNodes(ctx, nodes); err != nil {
		return false, err
	}
	m.Balancing = settings.Balancing
	m.NodeCount = settings.NodeCount
	return true, nil
}

func (r *loadBalancerSiteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state loadBalancerSiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Zero backends is valid on read even though Forge rejects an empty PUT.
	var want []siteLoadBalancingNode
	if len(state.Balancing.Elements()) > 0 {
		var err error
		want, err = plannedBalancingNodes(ctx, state.Balancing)
		if err != nil {
			resp.Diagnostics.AddError("Invalid stored load balancing configuration", err.Error())
			return
		}
	}
	_, err := r.readInto(ctx, &state, want, false)
	if retainCheckedRead(ctx, req, resp, state.Domain.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read balancer site", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *loadBalancerSiteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior loadBalancerSiteModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.Domain.Equal(prior.Domain) {
		resp.Diagnostics.AddError("Unable to update site backends", "The load-balancer domain does not match the prior site.")
		return
	}
	if configured(plan.BalancerMethod) {
		settings, previous := plan.settings(), prior.settings()
		if err := (&siteLoadBalancingResource{client: r.client}).updateNodes(ctx, &settings, previous, req.Config, resp); err != nil {
			resp.Diagnostics.AddError("Unable to update site backends", err.Error())
			return
		}
		prior.Balancing = settings.Balancing
		prior.NodeCount = settings.NodeCount
		prior.BalancerKeepaliveMaxConnections = settings.BalancerKeepaliveMaxConnections
	}
	prior.BalancerMethod = plan.BalancerMethod
	resp.Diagnostics.Append(resp.State.Set(ctx, &prior)...)
}

func (r *loadBalancerSiteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state loadBalancerSiteModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWaitAt(ctx, siteWritePath(state.Organization, state.ServerID, state.ID), siteReadPath(state.Organization, state.ID)); err != nil {
		resp.Diagnostics.AddError("Unable to delete balancer site", err.Error())
	}
}

func (r *loadBalancerSiteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}
