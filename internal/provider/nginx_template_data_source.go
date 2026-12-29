package provider

import (
	"context"
	"fmt"
	"net/url"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*nginxTemplateDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*nginxTemplateDataSource)(nil)
)

// NewNginxTemplateDataSource returns a new laravelforge_nginx_template data source.
func NewNginxTemplateDataSource() datasource.DataSource {
	return &nginxTemplateDataSource{}
}

type nginxTemplateDataSource struct {
	client *client.Client
}

type nginxTemplateDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Content      types.String `tfsdk:"content"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (d *nginxTemplateDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_nginx_template"
}

func (d *nginxTemplateDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Laravel Forge nginx template by ID on a server.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server the template belongs to.", Required: true},
			"id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the nginx template.", Required: true},
			"name":         schema.StringAttribute{MarkdownDescription: "Template name.", Computed: true},
			"content":      schema.StringAttribute{Sensitive: true, MarkdownDescription: "Nginx configuration template content.", Computed: true},
			"created_at":   schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":   schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *nginxTemplateDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *nginxTemplateDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data nginxTemplateDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Single reads are server-scoped (per the resource's links.self).
	path := fmt.Sprintf("/api/orgs/%s/servers/%d/nginx/templates/%d", url.PathEscape(data.Organization.ValueString()), data.ServerID.ValueInt64(), data.ID.ValueInt64())
	var a nginxTemplateAttributes
	if err := readNumericItem(ctx, d.client, path, data.ID, &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge nginx template", err.Error())
		return
	}

	data.Name = types.StringValue(a.Name)
	data.Content = types.StringValue(a.Content)
	data.CreatedAt = types.StringPointerValue(a.CreatedAt)
	data.UpdatedAt = types.StringPointerValue(a.UpdatedAt)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
