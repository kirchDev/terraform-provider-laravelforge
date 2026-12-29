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
	_ datasource.DataSource              = (*sslCertificateDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*sslCertificateDataSource)(nil)
)

// NewSSLCertificateDataSource returns a new laravelforge_ssl_certificate data source.
func NewSSLCertificateDataSource() datasource.DataSource {
	return &sslCertificateDataSource{}
}

type sslCertificateDataSource struct {
	client *client.Client
}

type sslCertificateDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	DomainID     types.Int64  `tfsdk:"domain_id"`
	ID           types.Int64  `tfsdk:"id"`

	Domain             types.String `tfsdk:"domain"`
	Type               types.String `tfsdk:"type"`
	RequestStatus      types.String `tfsdk:"request_status"`
	Status             types.String `tfsdk:"status"`
	Active             types.Bool   `tfsdk:"active"`
	Existing           types.Bool   `tfsdk:"existing"`
	CreatedAt          types.String `tfsdk:"created_at"`
	UpdatedAt          types.String `tfsdk:"updated_at"`
	VerificationMethod types.String `tfsdk:"verification_method"`
	KeyType            types.String `tfsdk:"key_type"`
	PreferredChain     types.String `tfsdk:"preferred_chain"`
}

func (d *sslCertificateDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssl_certificate"
}

func (d *sslCertificateDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Looks up a Forge SSL/TLS certificate by ID or reads the currently active certificate when `id` is omitted.",
		Attributes: map[string]schema.Attribute{
			"organization":        schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server the site belongs to.", Required: true},
			"site_id":             schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the site the domain belongs to.", Required: true},
			"domain_id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the domain the certificate is installed on.", Required: true},
			"id":                  schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric certificate ID. Omit to resolve the active certificate for this domain.", Optional: true, Computed: true},
			"domain":              schema.StringAttribute{MarkdownDescription: "Name of the parent domain. This is not a list of the names covered by the certificate.", Computed: true, DeprecationMessage: "Use the name from laravelforge_site_domain instead."},
			"type":                schema.StringAttribute{MarkdownDescription: "Certificate type.", Computed: true},
			"request_status":      schema.StringAttribute{MarkdownDescription: "Certificate request status.", Computed: true},
			"status":              schema.StringAttribute{MarkdownDescription: "Certificate status.", Computed: true},
			"active":              schema.BoolAttribute{MarkdownDescription: "Whether this certificate is the active one for the domain.", Computed: true},
			"existing":            schema.BoolAttribute{MarkdownDescription: "Compatibility flag derived from the certificate type.", Computed: true, DeprecationMessage: "Use type instead."},
			"verification_method": schema.StringAttribute{MarkdownDescription: "Let's Encrypt verification method reported by Forge.", Computed: true},
			"key_type":            schema.StringAttribute{MarkdownDescription: "Let's Encrypt key type.", Computed: true},
			"preferred_chain":     schema.StringAttribute{MarkdownDescription: "Preferred trust chain.", Computed: true},
			"updated_at":          schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
			"created_at":          schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *sslCertificateDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *sslCertificateDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data sslCertificateDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	domain := fmt.Sprintf("%s/domains/%d", siteWritePath(data.Organization, data.ServerID, data.SiteID), data.DomainID.ValueInt64())
	item := domain + "/certificates/active"
	if !data.ID.IsNull() {
		item = fmt.Sprintf("%s/certificates/%d", domain, data.ID.ValueInt64())
	}
	var a sslCertificateAttributes
	rawID, err := d.client.Get(ctx, item, &a)
	if data.ID.IsNull() && client.NotFound(err) {
		// Forge also publishes the singular active-certificate route.
		rawID, err = d.client.Get(ctx, domain+"/certificate", &a)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge SSL certificate", err.Error())
		return
	}
	id, err := orgNumericID(rawID)
	if err != nil || (!data.ID.IsNull() && data.ID.ValueInt64() != id) {
		resp.Diagnostics.AddError("Unexpected certificate ID", "Forge did not return the requested certificate ID.")
		return
	}
	data.ID = types.Int64Value(id)
	if a.Domain == nil {
		var parent siteDomainAttributes
		if err := readNumericItem(ctx, d.client, domain, data.DomainID, &parent); err != nil {
			resp.Diagnostics.AddError("Unable to read Forge certificate domain", err.Error())
			return
		}
		a.Domain = &parent.Name
	}
	data.Domain = types.StringPointerValue(a.Domain)
	data.VerificationMethod = types.StringPointerValue(a.VerificationMethod)
	data.KeyType = types.StringPointerValue(a.KeyType)
	data.PreferredChain = types.StringPointerValue(a.PreferredChain)
	data.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	data.Type = types.StringValue(a.Type)
	data.RequestStatus = types.StringPointerValue(a.RequestStatus)
	data.Status = types.StringPointerValue(a.Status)
	data.Active = types.BoolValue(a.Active)
	data.Existing = types.BoolValue(a.existing())
	data.CreatedAt = types.StringPointerValue(a.CreatedAt)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
