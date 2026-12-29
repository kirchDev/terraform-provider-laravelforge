package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*serverKeyDataSource)(nil)

// NewServerKeyDataSource reads the server's own public key.
func NewServerKeyDataSource() datasource.DataSource { return &serverKeyDataSource{} }

type serverKeyDataSource struct{ client *client.Client }

type serverKeyModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	PublicKey    types.String `tfsdk:"public_key"`
	Fingerprint  types.String `tfsdk:"fingerprint"`
}

func (d *serverKeyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_key"
}
func (d *serverKeyDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads the server's public SSH key and fingerprint without rotating it. Use server_ssh_keys for user access keys installed on the server.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug."},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Server ID."},
			"public_key":   schema.StringAttribute{Computed: true, MarkdownDescription: "Server public SSH key."},
			"fingerprint":  schema.StringAttribute{Computed: true, MarkdownDescription: "Public key fingerprint."},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}
func (d *serverKeyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected data source client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	d.client = c
}
func (d *serverKeyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var config serverKeyModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var a struct {
		PublicKey   string `json:"public_key"`
		Fingerprint string `json:"fingerprint"`
	}
	if _, err := d.client.Get(ctx, serverPath(config.Organization, config.ServerID)+"/key", &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge server key", err.Error())
		return
	}
	config.PublicKey = types.StringValue(a.PublicKey)
	config.Fingerprint = types.StringValue(a.Fingerprint)
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}
