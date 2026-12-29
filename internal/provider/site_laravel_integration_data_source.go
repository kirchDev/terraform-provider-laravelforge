package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*siteIntegrationDataSource)(nil)

type siteIntegrationDataSource struct {
	siteIntegration
	client *client.Client
}

func (d *siteIntegrationDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + d.typeSuffix()
}

func (d *siteIntegrationDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"organization":   schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
		"server_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the server hosting the site.", Required: true},
		"site_id":        schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the site.", Required: true},
		"id":             schema.StringAttribute{MarkdownDescription: "JSON:API identifier for this integration status.", Computed: true},
		"enabled":        schema.StringAttribute{MarkdownDescription: "Enablement flag reported by Forge as a string.", Computed: true},
		d.installedKey(): schema.BoolAttribute{MarkdownDescription: "Whether Forge detected the required package on the site.", Computed: true},
	}
	if d.slug == "laravel-scheduler" || d.slug == "laravel-maintenance" {
		attrs["enabled"] = schema.BoolAttribute{MarkdownDescription: "Whether the integration is enabled.", Computed: true}
	} else {
		attrs["background_process_id"] = schema.Int64Attribute{MarkdownDescription: "ID of the background process managed by Forge, if linked.", Computed: true}
	}
	switch d.slug {
	case "laravel-scheduler":
		attrs["laravel_installed"] = schema.StringAttribute{MarkdownDescription: "Whether Laravel is installed. Exposed as a string for compatibility.", Computed: true}
		attrs["scheduled_job_id"] = schema.Int64Attribute{MarkdownDescription: "ID of the scheduled job managed by Forge, if linked.", Computed: true}
	case "laravel-maintenance":
		attrs["status"] = schema.StringAttribute{MarkdownDescription: "Transition in progress (`enabling` or `disabling`), otherwise null.", Computed: true}
	case "octane", "reverb":
		attrs["port"] = schema.Int64Attribute{MarkdownDescription: "Configured port, if available.", Computed: true}
		if d.slug == "reverb" {
			attrs["host"] = schema.StringAttribute{MarkdownDescription: "Public Reverb host, if available.", Computed: true}
			attrs["connections"] = schema.Int64Attribute{MarkdownDescription: "Maximum concurrent Reverb connections, if available.", Computed: true}
		}
	}
	resp.Schema = schema.Schema{MarkdownDescription: "Reads the " + d.label + " status for a Laravel Forge site, including when the integration is disabled.", Attributes: attrs}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *siteIntegrationDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected data source client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.client = c
}

func (d *siteIntegrationDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	endpoint := d.endpoint(ctx, req.Config, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	status, err := d.read(ctx, d.client, endpoint)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read "+d.label, err.Error())
		return
	}
	resp.State.Raw = req.Config.Raw
	resp.Diagnostics.Append(d.setStatus(ctx, &resp.State, status, false)...)
}
