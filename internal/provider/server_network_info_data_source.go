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

var (
	_ datasource.DataSource              = (*serverNetworkInfoDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serverNetworkInfoDataSource)(nil)
)

// NewServerNetworkInfoDataSource returns a new laravelforge_server_network_info data source.
func NewServerNetworkInfoDataSource() datasource.DataSource {
	return &serverNetworkInfoDataSource{}
}

type serverNetworkInfoDataSource struct {
	client *client.Client
}

type serverNetworkInfoDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	Servers      types.Set    `tfsdk:"servers"`
	ServerCount  types.Int64  `tfsdk:"server_count"`
}

func (d *serverNetworkInfoDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_network_info"
}

func (d *serverNetworkInfoDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the member IDs and count of servers sharing this Forge server's private network.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server whose network membership is read.", Required: true},
			"servers":      schema.SetAttribute{MarkdownDescription: "Numeric IDs of the servers in this server's network.", ElementType: types.Int64Type, Computed: true},
			"server_count": schema.Int64Attribute{MarkdownDescription: "Number of servers in this server's network.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *serverNetworkInfoDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *serverNetworkInfoDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverNetworkInfoDataSourceModel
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
	data.ServerCount = types.Int64Value(int64(len(members.Elements())))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
