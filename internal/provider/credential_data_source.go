package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
)

// NewCredentialDataSource keeps the original short name for existing modules.
func NewCredentialDataSource() datasource.DataSource {
	return &credentialDataSource{}
}

type credentialDataSource struct {
	orgServerCredentialDataSource
}

func (d *credentialDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_credential"
}

func (d *credentialDataSource) Schema(ctx context.Context, req datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	d.orgServerCredentialDataSource.Schema(ctx, req, resp)
	resp.Schema.MarkdownDescription = "**Deprecated.** Use the `laravelforge_org_server_credential` data source with the same `organization` and `id` arguments. Update references to the new data source name.\n\n" + resp.Schema.MarkdownDescription
	resp.Schema.DeprecationMessage = "Use laravelforge_org_server_credential with the same organization and id arguments."
}
