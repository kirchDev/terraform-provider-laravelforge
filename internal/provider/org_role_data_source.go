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
	_ datasource.DataSource              = (*orgRoleDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgRoleDataSource)(nil)
)

// NewOrgRoleDataSource returns a new laravelforge_org_role data source.
func NewOrgRoleDataSource() datasource.DataSource {
	return &orgRoleDataSource{}
}

type orgRoleDataSource struct {
	client *client.Client
}

type orgRoleDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.String `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Permissions  types.Set    `tfsdk:"permissions"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (d *orgRoleDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_role"
}

func (d *orgRoleDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single custom role within a Laravel Forge organization by ID.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"id":           schema.StringAttribute{Validators: numericStringIDValidators(), MarkdownDescription: "ID of the role.", Required: true},
			"name":         schema.StringAttribute{MarkdownDescription: "Role name.", Computed: true},
			"permissions":  schema.SetAttribute{MarkdownDescription: "Permission names assigned to this custom role.", ElementType: types.StringType, Computed: true},
			"created_at":   schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":   schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgRoleDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgRoleDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgRoleDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	r := orgRoleResource{client: d.client}
	role := orgRoleResourceModel{Organization: data.Organization, ID: data.ID}
	if err := r.readInto(ctx, &role); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge role", err.Error())
		return
	}
	data.Name, data.Permissions = role.Name, role.Permissions
	data.CreatedAt, data.UpdatedAt = role.CreatedAt, role.UpdatedAt
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
