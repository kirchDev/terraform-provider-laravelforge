package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// NewDaemonDataSource keeps the original daemon lookup available to existing modules.
func NewDaemonDataSource() datasource.DataSource { return &daemonDataSource{} }

type daemonDataSource struct {
	serverBackgroundProcessDataSource
}

func (d *daemonDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_daemon"
}

func (d *daemonDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	d.serverBackgroundProcessDataSource.Schema(ctx, req, resp)
	resp.Schema.DeprecationMessage = "Use laravelforge_server_background_process with the same organization, server_id and id arguments."
	resp.Schema.MarkdownDescription = "Deprecated alias of `laravelforge_server_background_process`. Change the data source type and its references without changing the lookup arguments."
	describeDataSourceAccess(ctx, d, resp)
}
