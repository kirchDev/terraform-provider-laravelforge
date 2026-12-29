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
	_ datasource.DataSource              = (*webhookDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*webhookDataSource)(nil)
)

// NewWebhookDataSource returns a new laravelforge_webhook data source.
func NewWebhookDataSource() datasource.DataSource {
	return &webhookDataSource{}
}

type webhookDataSource struct {
	client *client.Client
}

// webhookAttributes mirrors the JSON:API "attributes" of a site webhook.
type webhookAttributes struct {
	URL       string  `json:"url"`
	CreatedAt string  `json:"created_at"`
	UpdatedAt *string `json:"updated_at"`
}

type webhookDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	ID           types.Int64  `tfsdk:"id"`
	URL          types.String `tfsdk:"url"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (d *webhookDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_webhook"
}

func (d *webhookDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single Laravel Forge site deployment webhook by ID.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the server the site belongs to.", Required: true},
			"site_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the site the webhook belongs to.", Required: true},
			"id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the webhook.", Required: true},
			"url":          schema.StringAttribute{Sensitive: true, MarkdownDescription: "URL the webhook posts to on deployment.", Computed: true},
			"updated_at":   schema.StringAttribute{Computed: true, MarkdownDescription: "Last update timestamp."},
			"created_at":   schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *webhookDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *webhookDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data webhookDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	path := fmt.Sprintf("%s/webhooks/%d", siteWritePath(data.Organization, data.ServerID, data.SiteID), data.ID.ValueInt64())
	var a webhookAttributes
	if err := readNumericItem(ctx, d.client, path, data.ID, &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge webhook", err.Error())
		return
	}

	data.URL = types.StringValue(a.URL)
	data.CreatedAt = types.StringValue(a.CreatedAt)
	data.UpdatedAt = types.StringPointerValue(a.UpdatedAt)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
