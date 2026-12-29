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
	_ datasource.DataSource              = (*serverArchiveDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serverArchiveDataSource)(nil)
)

// NewServerArchiveDataSource lists archived servers for an organization.
func NewServerArchiveDataSource() datasource.DataSource {
	return &serverArchiveDataSource{}
}

type serverArchiveDataSource struct {
	client *client.Client
}

type serverArchiveDataSourceModel struct {
	Organization types.String   `tfsdk:"organization"`
	Servers      []serverFields `tfsdk:"servers"`
}

func (d *serverArchiveDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_archive"
}

func (d *serverArchiveDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Lists archived servers. Archiving retains provider infrastructure and its charges.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Slug of the Forge organization whose archived servers to list.", Required: true},
			"servers": schema.ListNestedAttribute{
				MarkdownDescription: "Archived servers belonging to the organization.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{
					Attributes: serverDataAttributes(),
				},
			},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *serverArchiveDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *serverArchiveDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverArchiveDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	path := fmt.Sprintf("/api/orgs/%s/servers/archives", url.PathEscape(data.Organization.ValueString()))
	raw, err := d.client.List(ctx, path)
	if err != nil {
		resp.Diagnostics.AddError("Unable to list Forge archived servers", err.Error())
		return
	}

	data.Servers = make([]serverFields, 0, len(raw))

	for _, item := range raw {
		server, err := decodeServer(item)
		if err != nil {
			resp.Diagnostics.AddError("Unable to decode Forge archived server", err.Error())
			return
		}
		data.Servers = append(data.Servers, server)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
