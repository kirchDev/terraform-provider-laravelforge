package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*siteHeartbeatDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*siteHeartbeatDataSource)(nil)
)

// NewSiteHeartbeatDataSource returns a new laravelforge_site_heartbeat data source.
func NewSiteHeartbeatDataSource() datasource.DataSource {
	return &siteHeartbeatDataSource{}
}

type siteHeartbeatDataSource struct {
	client *client.Client
}

func (d *siteHeartbeatDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_heartbeat"
}

func (d *siteHeartbeatDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single heartbeat monitor on a Laravel Forge site by ID.",
		Attributes: map[string]schema.Attribute{
			"organization":     schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":        schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server that owns the site.", Required: true},
			"site_id":          schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the site the heartbeat belongs to.", Required: true},
			"id":               schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the heartbeat.", Required: true},
			"name":             schema.StringAttribute{MarkdownDescription: "The name of the heartbeat.", Computed: true},
			"grace_period":     schema.Int64Attribute{MarkdownDescription: "The duration (in minutes) after which a heartbeat is considered missing.", Computed: true},
			"frequency":        schema.Int64Attribute{MarkdownDescription: "The interval (in minutes) at which the client is expected to send a ping.", Computed: true},
			"custom_frequency": schema.StringAttribute{MarkdownDescription: "A cron expression representing the custom frequency, used when `frequency` is -1.", Computed: true},
			"status":           schema.StringAttribute{MarkdownDescription: "Current heartbeat status (`pending`, `beating`, or `missing`).", Computed: true},
			"ping_url":         schema.StringAttribute{MarkdownDescription: "Private URL used to report a heartbeat. Protect access to the state file.", Sensitive: true, Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *siteHeartbeatDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *siteHeartbeatDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data siteHeartbeatResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if err := data.read(ctx, d.client); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge heartbeat", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
