package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// laravelforge_server_network data source: reads a server's private-network
// membership (the set of other server IDs it can reach). Reuses the resource's
// serverNetworkMemberAttributes for the member id shape.

var (
	_ datasource.DataSource              = (*serverNetworkDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serverNetworkDataSource)(nil)
)

// NewServerNetworkDataSource returns a new laravelforge_server_network data source.
func NewServerNetworkDataSource() datasource.DataSource {
	return &serverNetworkDataSource{}
}

type serverNetworkDataSource struct {
	client *client.Client
}

type serverNetworkDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	Servers      types.Set    `tfsdk:"servers"`
}

func (d *serverNetworkDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_network"
}

func (d *serverNetworkDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the IDs of the other servers reachable through this Forge server's private network.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server whose network membership is read.", Required: true},
			"servers": schema.SetAttribute{
				MarkdownDescription: "Set of server IDs currently in this server's network.",
				ElementType:         types.Int64Type,
				Computed:            true,
			},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *serverNetworkDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *serverNetworkDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverNetworkDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	path := fmt.Sprintf("/api/orgs/%s/servers/%d/network", url.PathEscape(data.Organization.ValueString()), data.ServerID.ValueInt64())
	members, err := readServerNetworkMembers(ctx, d.client, path)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge server network", err.Error())
		return
	}
	data.Servers = members
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
