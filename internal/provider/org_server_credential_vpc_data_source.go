package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ datasource.DataSource              = (*orgServerCredentialVpcDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*orgServerCredentialVpcDataSource)(nil)
)

// NewOrgServerCredentialVpcDataSource returns a new laravelforge_org_server_credential_vpc data source.
func NewOrgServerCredentialVpcDataSource() datasource.DataSource {
	return &orgServerCredentialVpcDataSource{}
}

type orgServerCredentialVpcDataSource struct {
	client *client.Client
}

func (d *orgServerCredentialVpcDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_org_server_credential_vpc"
}

func (d *orgServerCredentialVpcDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single VPC (private network) at a server provider by ID, via a Forge organization's server credential and region.",
		Attributes: map[string]schema.Attribute{
			"organization":    schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"credential":      schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server credential used to reach the provider.", Required: true},
			"region":          schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Provider region the VPC is in.", Required: true},
			"id":              schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "ID of the VPC at the provider.", Required: true},
			"name":            schema.StringAttribute{MarkdownDescription: "Name of the VPC.", Computed: true},
			"provider_region": schema.StringAttribute{MarkdownDescription: "Region reported by the provider. The `region` argument remains the lookup identifier.", Computed: true},
			"subnets": schema.ListNestedAttribute{
				MarkdownDescription: "Subnets reported by the cloud provider.",
				Computed:            true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"id":         schema.StringAttribute{MarkdownDescription: "Provider subnet ID.", Computed: true},
					"name":       schema.StringAttribute{MarkdownDescription: "Provider subnet name.", Computed: true},
					"cidr_block": schema.StringAttribute{MarkdownDescription: "Subnet CIDR block.", Computed: true},
				}},
			},
			"cidr_block": schema.StringAttribute{MarkdownDescription: "CIDR block of the VPC.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *orgServerCredentialVpcDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *orgServerCredentialVpcDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	vpc := orgServerCredentialVpcResource{client: d.client}
	if err := vpc.readInto(ctx, &data); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge VPC", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
