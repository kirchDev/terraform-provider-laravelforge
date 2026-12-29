package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*orgTeamInviteDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgTeamInviteDataSource)(nil)
)

// NewOrgTeamInviteDataSource returns a new laravelforge_org_team_invite data source.
func NewOrgTeamInviteDataSource() datasource.DataSource {
	return &orgTeamInviteDataSource{}
}

type orgTeamInviteDataSource struct {
	client *client.Client
}

func (d *orgTeamInviteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_invite"
}

func (d *orgTeamInviteDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single pending Laravel Forge team invitation by ID.",
		Attributes: map[string]schema.Attribute{
			"organization":    schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"organization_id": schema.StringAttribute{MarkdownDescription: "JSON:API organization ID when Forge includes the relationship.", Computed: true},
			"team_id":         schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the team.", Required: true},
			"id":              schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the invitation.", Required: true},
			"role_id":         schema.Int64Attribute{MarkdownDescription: "ID of the assigned role when returned by Forge.", Computed: true},
			"email":           schema.StringAttribute{MarkdownDescription: "Email address of the invited member.", Computed: true},
			"created_at":      schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":      schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgTeamInviteDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgTeamInviteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgTeamInviteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r := orgTeamInviteResource{client: d.client}
	if err := r.readInto(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge team invite", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
