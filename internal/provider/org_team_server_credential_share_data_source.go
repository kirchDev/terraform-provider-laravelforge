package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*orgTeamServerCredentialShareDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgTeamServerCredentialShareDataSource)(nil)
)

// NewOrgTeamServerCredentialShareDataSource looks up a team credential share.
func NewOrgTeamServerCredentialShareDataSource() datasource.DataSource {
	return &orgTeamServerCredentialShareDataSource{}
}

type orgTeamServerCredentialShareDataSource struct {
	client *client.Client
}

func (d *orgTeamServerCredentialShareDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_server_credential_share"
}

func (d *orgTeamServerCredentialShareDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a server credential shared with a specific team. The lookup fails if the team has no access to the credential.",
		Attributes: map[string]schema.Attribute{
			"organization":   schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Slug of the Forge organization that owns the credential.", Required: true},
			"team_id":        schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the team that has access to the credential.", Required: true},
			"credential_id":  schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the shared server credential.", Required: true},
			"name":           schema.StringAttribute{MarkdownDescription: "Credential name.", Computed: true},
			"cloud_provider": schema.StringAttribute{MarkdownDescription: "Provider the credential authenticates against, e.g. `Hetzner Cloud` (Forge API `provider`; renamed because `provider` is reserved in HCL).", Computed: true},
			"in_use":         schema.BoolAttribute{MarkdownDescription: "Whether the credential is currently in use by a server.", Computed: true},
			"created_at":     schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":     schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgTeamServerCredentialShareDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgTeamServerCredentialShareDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgServerCredentialResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	share := orgServerCredentialResource{client: d.client}
	if err := share.readInto(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge team credential share", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
