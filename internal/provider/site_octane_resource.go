package provider

import (
	"context"
	"strconv"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var siteOctaneIntegration = siteIntegration{slug: "octane", label: "Laravel Octane"}

// NewSiteOctaneResource enables Laravel Octane on one site.
func NewSiteOctaneResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteOctaneIntegration}
}

func siteOctaneSchema(attrs map[string]schema.Attribute) string {
	attrs["port"] = schema.StringAttribute{
		MarkdownDescription: "TCP port for Octane, provided as a decimal string.",
		Required:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["server"] = schema.StringAttribute{
		MarkdownDescription: "Octane application server. Choose `swoole`, `roadrunner` or `frankenphp`.",
		Required:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["installed_port"] = schema.Int64Attribute{MarkdownDescription: "Port reported by Forge, if available.", Computed: true}
	return " Set `OCTANE_SERVER` in the site environment before enabling Octane. Forge omits the server implementation on reads. Append it to the import ID, for example `/frankenphp`, to retain it."
}

func validSiteOctaneServer(server string) bool {
	return server == "swoole" || server == "roadrunner" || server == "frankenphp"
}

func siteIntegrationPort(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) string {
	var port types.String
	diags.Append(input.GetAttribute(ctx, path.Root("port"), &port)...)
	if !port.IsUnknown() && !port.IsNull() {
		n, err := strconv.ParseUint(port.ValueString(), 10, 16)
		if err != nil || n == 0 {
			diags.AddAttributeError(path.Root("port"), "Invalid port", "Use a decimal port number from 1 to 65535.")
		}
	}
	return port.ValueString()
}

func siteOctaneBody(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) map[string]any {
	var server types.String
	diags.Append(input.GetAttribute(ctx, path.Root("server"), &server)...)
	if !server.IsNull() && !server.IsUnknown() && !validSiteOctaneServer(server.ValueString()) {
		diags.AddAttributeError(path.Root("server"), "Invalid Octane server", "Choose swoole, roadrunner or frankenphp.")
	}
	return map[string]any{"port": siteIntegrationPort(ctx, input, diags), "server": server.ValueString()}
}
