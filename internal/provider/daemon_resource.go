package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
)

// Older daemon configurations have no name. Do not copy a potentially
// sensitive command into the process display name.
const daemonDefaultName = "Terraform daemon"

// NewDaemonResource preserves the original resource address for existing modules.
func NewDaemonResource() resource.Resource { return &daemonResource{} }

type daemonResource struct{ backgroundProcessResource }

func (r *daemonResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_daemon"
}

func (r *daemonResource) Schema(ctx context.Context, req resource.SchemaRequest, resp *resource.SchemaResponse) {
	r.backgroundProcessResource.Schema(ctx, req, resp)
	resp.Schema.DeprecationMessage = "Use laravelforge_server_background_process. Migrate with a moved block or remove the old address from state without destroying the process and import organization/server_id/background_process_id at the new address."
	resp.Schema.MarkdownDescription = "Deprecated alias of `laravelforge_server_background_process`. Preserve the original arguments, set `name` (default `Terraform daemon`) and `processes` (default 1), and follow the [moved block example](https://github.com/kirchDev/terraform-provider-laravelforge/blob/main/MIGRATION.md#resource-addresses-and-imports). " +
		"If your CLI cannot move between types, forget the old address without destroying the process and import `organization/server_id/background_process_id` at the new address before applying. Avoid managing the same process twice."
	resp.Schema.Attributes["name"] = schema.StringAttribute{MarkdownDescription: "Display name. When omitted, the provider sends `Terraform daemon`.", Optional: true}
	resp.Schema.Attributes["processes"] = schema.Int64Attribute{
		MarkdownDescription: "Concurrent processes. Defaults to 1 on creation. Changing this replaces the process.",
		Optional:            true,
		Computed:            true,
		PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplaceIfConfigured()},
	}
}
