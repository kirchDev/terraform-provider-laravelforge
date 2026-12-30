package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- Data source: looks up a single server shared with a team. ---
//
// Reads the team's servers index and returns the entry whose id matches
// server_id. Reuses orgTeamServerShareAttributes from the resource file.

var (
	_ datasource.DataSource              = (*orgTeamServerShareDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgTeamServerShareDataSource)(nil)
)

// NewOrgTeamServerShareDataSource returns a new laravelforge_org_team_server_share data source.
func NewOrgTeamServerShareDataSource() datasource.DataSource {
	return &orgTeamServerShareDataSource{}
}

type orgTeamServerShareDataSource struct {
	client *client.Client
}

func (d *orgTeamServerShareDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_server_share"
}

func (d *orgTeamServerShareDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Laravel Forge server shared with a team by server ID.",
		Attributes: map[string]schema.Attribute{
			"organization":       schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"team_id":            schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the team the server is shared with.", Required: true},
			"server_id":          schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the shared server.", Required: true},
			"name":               schema.StringAttribute{MarkdownDescription: "Server name.", Computed: true},
			"slug":               schema.StringAttribute{MarkdownDescription: "Server slug.", Computed: true},
			"type":               schema.StringAttribute{MarkdownDescription: "Server type (e.g. `app`, `web`, `database`).", Computed: true},
			"cloud_provider":     schema.StringAttribute{MarkdownDescription: "Underlying server provider (Forge API `provider`; renamed because `provider` is reserved in HCL).", Computed: true},
			"region":             schema.StringAttribute{MarkdownDescription: "Region the server runs in.", Computed: true},
			"size":               schema.StringAttribute{MarkdownDescription: "Server size / plan.", Computed: true},
			"ip_address":         schema.StringAttribute{MarkdownDescription: "Public IP address.", Computed: true},
			"private_ip_address": schema.StringAttribute{MarkdownDescription: "Private IP address.", Computed: true},
			"php_version":        schema.StringAttribute{MarkdownDescription: "Installed PHP version.", Computed: true},
			"is_ready":           schema.BoolAttribute{MarkdownDescription: "Whether the server has finished provisioning.", Computed: true},
			"created_at":         schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"credential_id":      schema.Int64Attribute{MarkdownDescription: "ID of the provisioning credential.", Computed: true},
			"ubuntu_version":     schema.StringAttribute{MarkdownDescription: "Installed Ubuntu version.", Computed: true},
			"ssh_port":           schema.Int64Attribute{MarkdownDescription: "SSH port.", Computed: true},
			"identifier":         schema.StringAttribute{MarkdownDescription: "Cloud provider server identifier.", Computed: true},
			"php_cli_version":    schema.StringAttribute{MarkdownDescription: "PHP version used by the command line.", Computed: true},
			"opcache_status":     schema.StringAttribute{MarkdownDescription: "Current OPcache status.", Computed: true},
			"database_type":      schema.StringAttribute{MarkdownDescription: "Database engine.", Computed: true},
			"db_status":          schema.StringAttribute{MarkdownDescription: "Database service status.", Computed: true},
			"redis_status":       schema.StringAttribute{MarkdownDescription: "Redis service status.", Computed: true},
			"revoked":            schema.BoolAttribute{MarkdownDescription: "Whether Forge access has been revoked.", Computed: true},
			"updated_at":         schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
			"connection_status":  schema.StringAttribute{MarkdownDescription: "Forge connection status.", Computed: true},
			"timezone":           schema.StringAttribute{MarkdownDescription: "Server time zone.", Computed: true},
			"local_public_key":   schema.StringAttribute{MarkdownDescription: "Public SSH key of the server.", Computed: true},
			"tag_ids":            schema.SetAttribute{MarkdownDescription: "Tag IDs when Forge includes the relationship.", Computed: true, ElementType: types.StringType},
			"php_version_ids":    schema.SetAttribute{MarkdownDescription: "PHP version IDs when Forge includes the relationship.", Computed: true, ElementType: types.StringType},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgTeamServerShareDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgTeamServerShareDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgTeamServerShareModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	share := orgTeamServerShareResource{client: d.client}
	if err := share.readInto(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge team server share", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
