package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
)

// NewWorkerResource preserves the original resource address for existing modules.
func NewWorkerResource() resource.Resource { return &workerResource{} }

type workerResource struct{ backgroundProcessResource }

func (r *workerResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_worker"
}

func (r *workerResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.backgroundProcessResource.Schema(ctx, req, resp)
	resp.Schema.DeprecationMessage = "Use laravelforge_server_background_process. Migrate with a moved block or remove the old address from state without destroying the process and import organization/server_id/background_process_id at the new address."
	resp.Schema.MarkdownDescription = "Deprecated alias of `laravelforge_server_background_process`. Preserve the original arguments and follow the [moved block example](https://github.com/kirchDev/terraform-provider-laravelforge/blob/main/MIGRATION.md#resource-addresses-and-imports). " +
		"If your CLI cannot move between types, forget the old address without destroying the process and import `organization/server_id/background_process_id` at the new address before applying. Avoid managing the same process twice."
}
