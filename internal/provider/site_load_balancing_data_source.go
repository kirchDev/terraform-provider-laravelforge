package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*siteLoadBalancingDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*siteLoadBalancingDataSource)(nil)
)

// NewSiteLoadBalancingDataSource returns a new laravelforge_site_load_balancing data source.
func NewSiteLoadBalancingDataSource() datasource.DataSource {
	return &siteLoadBalancingDataSource{}
}

type siteLoadBalancingDataSource struct {
	client *client.Client
}

type siteLoadBalancingDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	NodeCount    types.Int64  `tfsdk:"node_count"`
	Balancing    types.List   `tfsdk:"balancing"`
}

func (d *siteLoadBalancingDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_load_balancing"
}

func (d *siteLoadBalancingDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads all load-balancing nodes and their traffic settings on a Laravel Forge balancer site.",
		Attributes: map[string]schema.Attribute{
			"balancing": schema.ListNestedAttribute{
				MarkdownDescription: "Backend nodes configured for the balancer site.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":        schema.StringAttribute{MarkdownDescription: "Forge node ID.", Computed: true},
					"server_id": schema.Int64Attribute{MarkdownDescription: "ID of the backend server.", Computed: true},
					"weight":    schema.Int64Attribute{MarkdownDescription: "Relative traffic weight, at least one.", Computed: true},
					"port":      schema.Int64Attribute{MarkdownDescription: "Backend port from 1 to 65535.", Computed: true},
					"backup":    schema.BoolAttribute{MarkdownDescription: "Use this node only when primary nodes are unavailable.", Computed: true},
					"down":      schema.BoolAttribute{MarkdownDescription: "Pause traffic to this node.", Computed: true},
				}},
			},
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server that owns the balancer site.", Required: true},
			"site_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the balancer site.", Required: true},
			"node_count":   schema.Int64Attribute{MarkdownDescription: "Number of load-balancing nodes configured for the site.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *siteLoadBalancingDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Data Source Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	d.client = c
}

func (d *siteLoadBalancingDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data siteLoadBalancingDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	path := siteWritePath(data.Organization, data.ServerID, data.SiteID) + "/load-balancing-nodes"
	nodes, err := readBalancingNodes(ctx, d.client, path)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge load-balancing nodes", err.Error())
		return
	}

	value, diags := types.ListValueFrom(ctx, siteLoadBalancingNodeType, nodes)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Balancing = value
	data.NodeCount = types.Int64Value(int64(len(nodes)))

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
