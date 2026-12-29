package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*orgTeamRecipeShareDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgTeamRecipeShareDataSource)(nil)
)

// NewOrgTeamRecipeShareDataSource returns a new laravelforge_org_team_recipe_share data source.
func NewOrgTeamRecipeShareDataSource() datasource.DataSource {
	return &orgTeamRecipeShareDataSource{}
}

type orgTeamRecipeShareDataSource struct {
	client *client.Client
}

func (d *orgTeamRecipeShareDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_team_recipe_share"
}

func (d *orgTeamRecipeShareDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a recipe that is shared with a team in a Laravel Forge organization.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"team_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the team the recipe is shared with.", Required: true},
			"recipe_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the shared recipe.", Required: true},
			"name":         schema.StringAttribute{MarkdownDescription: "Name of the shared recipe.", Computed: true},
			"script":       schema.StringAttribute{MarkdownDescription: "Script executed by Forge. Its contents are stored in state.", Computed: true, Sensitive: true},
			"user":         schema.StringAttribute{MarkdownDescription: "User the recipe runs as.", Computed: true},
			"created_at":   schema.StringAttribute{MarkdownDescription: "Recipe creation timestamp.", Computed: true},
			"updated_at":   schema.StringAttribute{MarkdownDescription: "Recipe last-update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgTeamRecipeShareDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgTeamRecipeShareDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgTeamRecipeShareResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	share := orgTeamRecipeShareResource{client: d.client}
	if err := share.readInto(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge recipe share", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
