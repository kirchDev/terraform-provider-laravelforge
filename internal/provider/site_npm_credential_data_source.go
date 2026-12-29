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
	_ datasource.DataSource              = (*siteNpmCredentialDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*siteNpmCredentialDataSource)(nil)
)

// NewSiteNpmCredentialDataSource returns a new laravelforge_site_npm_credential
// data source.
func NewSiteNpmCredentialDataSource() datasource.DataSource {
	return &siteNpmCredentialDataSource{}
}

type siteNpmCredentialDataSource struct {
	client *client.Client
}

type siteNpmCredentialDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	ID           types.String `tfsdk:"id"`
	Registry     types.String `tfsdk:"registry"`
	Token        types.String `tfsdk:"token"`
	Scopes       types.Set    `tfsdk:"scopes"`
}

func (d *siteNpmCredentialDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_npm_credential"
}

func (d *siteNpmCredentialDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single NPM registry credential for a Laravel Forge site by registry.",
		Attributes: map[string]schema.Attribute{
			"id":           schema.StringAttribute{MarkdownDescription: "Opaque credential ID returned by Forge.", Computed: true},
			"scopes":       schema.SetAttribute{MarkdownDescription: "Package scopes routed to this registry, for example `@myorg` or `@awesome.me`.", ElementType: types.StringType, Computed: true},
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server hosting the site.", Required: true},
			"site_id":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the site the credential belongs to.", Required: true},
			"registry":     schema.StringAttribute{Validators: credentialValidators(), MarkdownDescription: "Registry host. Forge strips the URL scheme and trailing slashes.", Required: true},
			"token":        schema.StringAttribute{MarkdownDescription: "Registry authentication token. Sensitive values are stored in Terraform state.", Computed: true, Sensitive: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *siteNpmCredentialDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *siteNpmCredentialDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data siteNpmCredentialDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	item := siteNpmCredentialPath(data.Organization, data.ServerID, data.SiteID, data.Registry.ValueString())
	var a siteNpmCredentialAttributes
	id, err := d.client.Get(ctx, item, &a)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge npm credential", err.Error())
		return
	}
	if a.Registry != "" && normalizeNpmRegistry(a.Registry) != normalizeNpmRegistry(data.Registry.ValueString()) {
		resp.Diagnostics.AddError("Unexpected Forge credential", "Forge returned a different registry.")
		return
	}
	data.ID = types.StringValue(id)
	data.Token = types.StringPointerValue(a.Token)
	scopes, diags := types.SetValueFrom(ctx, types.StringType, a.Scopes)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	data.Scopes = scopes

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
