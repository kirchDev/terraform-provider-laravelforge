package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*teamDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*teamDataSource)(nil)
)

// NewTeamDataSource returns a new laravelforge_team data source.
func NewTeamDataSource() datasource.DataSource {
	return &teamDataSource{}
}

type teamDataSource struct {
	client *client.Client
}

// Forge exposes members and pending invites at separate team endpoints.
type teamAttributes struct {
	Name      string  `json:"name"`
	CreatedAt *string `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type teamDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Users        types.Set    `tfsdk:"users"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (d *teamDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_team"
}

func (d *teamDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Laravel Forge team by ID within an organization.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the team.", Required: true},
			"name":         schema.StringAttribute{MarkdownDescription: "Team name.", Computed: true},
			"users": schema.SetNestedAttribute{
				MarkdownDescription: "Current team memberships and their assigned roles.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":      schema.Int64Attribute{MarkdownDescription: "Organization user ID.", Computed: true},
					"role_id": schema.Int64Attribute{MarkdownDescription: "Assigned role ID when returned by Forge.", Computed: true},
				}},
			},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *teamDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *teamDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data teamDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	team := teamResourceModel{Organization: data.Organization, ID: data.ID}
	r := teamResource{client: d.client}
	if err := r.readInto(ctx, &team); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge team", err.Error())
		return
	}
	data.Name, data.Users = team.Name, team.Users
	data.CreatedAt, data.UpdatedAt = team.CreatedAt, team.UpdatedAt
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
