package provider

import (
	"context"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var siteReverbIntegration = siteIntegration{slug: "reverb", label: "Laravel Reverb"}

// NewSiteReverbResource enables Laravel Reverb on one site.
func NewSiteReverbResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteReverbIntegration}
}

func siteReverbSchema(attrs map[string]schema.Attribute) {
	attrs["host"] = schema.StringAttribute{
		MarkdownDescription: "Public hostname for Reverb connections.",
		Required:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["port"] = schema.StringAttribute{
		MarkdownDescription: "TCP port for Reverb, provided as a decimal string.",
		Required:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["connections"] = schema.Int64Attribute{
		MarkdownDescription: "Maximum concurrent connections, from 1 through 50000.",
		Required:            true,
		PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
	}
	attrs["installed_host"] = schema.StringAttribute{MarkdownDescription: "Public hostname reported by Forge, if available.", Computed: true}
	attrs["installed_port"] = schema.Int64Attribute{MarkdownDescription: "Port reported by Forge, if available.", Computed: true}
	attrs["installed_connections"] = schema.Int64Attribute{MarkdownDescription: "Connection limit reported by Forge, if available.", Computed: true}
}

func siteReverbBody(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) map[string]any {
	var host types.String
	var connections types.Int64
	diags.Append(input.GetAttribute(ctx, path.Root("host"), &host)...)
	diags.Append(input.GetAttribute(ctx, path.Root("connections"), &connections)...)
	if !host.IsNull() && !host.IsUnknown() && strings.TrimSpace(host.ValueString()) == "" {
		diags.AddAttributeError(path.Root("host"), "Invalid Reverb hostname", "Supply a public hostname for Reverb.")
	}
	if !connections.IsNull() && !connections.IsUnknown() && (connections.ValueInt64() < 1 || connections.ValueInt64() > 50000) {
		diags.AddAttributeError(path.Root("connections"), "Invalid Reverb connection limit", "Choose a value from 1 through 50000.")
	}
	return map[string]any{"host": host.ValueString(), "port": siteIntegrationPort(ctx, input, diags), "connections": connections.ValueInt64()}
}
