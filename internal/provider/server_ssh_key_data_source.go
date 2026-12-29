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
	_ datasource.DataSource              = (*serverSSHKeyDataSource)(nil)
	_ datasource.DataSourceWithConfigure = (*serverSSHKeyDataSource)(nil)
)

// NewServerSSHKeyDataSource returns a new laravelforge_server_ssh_key data source.
func NewServerSSHKeyDataSource() datasource.DataSource {
	return &serverSSHKeyDataSource{}
}

type serverSSHKeyDataSource struct {
	client *client.Client
}

type serverSSHKeyDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	User         types.String `tfsdk:"user"`
	Username     types.String `tfsdk:"username"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
	CreatedBy    types.Int64  `tfsdk:"created_by"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (d *serverSSHKeyDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_ssh_key"
}

func (d *serverSSHKeyDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Fetches a single SSH key on a Laravel Forge server by ID.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":    schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the server the SSH key belongs to.", Required: true},
			"id":           schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the SSH key.", Required: true},
			"name":         schema.StringAttribute{MarkdownDescription: "Display name of the SSH key.", Computed: true},
			"user":         schema.StringAttribute{MarkdownDescription: "System user the key is installed for.", Computed: true},
			"username":     schema.StringAttribute{MarkdownDescription: "Legacy alias of `user`.", Computed: true, DeprecationMessage: "Use user for the SSH key's system account."},
			"status":       schema.StringAttribute{MarkdownDescription: "Installation status.", Computed: true},
			"created_by":   schema.Int64Attribute{MarkdownDescription: "Forge user ID of the key creator, when available.", Computed: true},
			"updated_at":   schema.StringAttribute{MarkdownDescription: "Time the key was last updated.", Computed: true},
			"created_at":   schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *serverSSHKeyDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *serverSSHKeyDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverSSHKeyDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}

	// Single-key reads are server-scoped (the item route), confirmed against the
	// live API.
	path := fmt.Sprintf("/api/orgs/%s/servers/%d/ssh-keys/%d", url.PathEscape(data.Organization.ValueString()), data.ServerID.ValueInt64(), data.ID.ValueInt64())
	var a serverSSHKeyAttributes
	if err := readNumericItem(ctx, d.client, path, data.ID, &a); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge SSH key", err.Error())
		return
	}

	data.Name = types.StringValue(a.Name)
	data.User = types.StringValue(a.systemUser())
	data.Username = data.User
	data.CreatedBy = types.Int64PointerValue(a.CreatedBy)
	data.UpdatedAt = types.StringValue(a.UpdatedAt)
	data.Status = types.StringValue(a.Status)
	data.CreatedAt = types.StringValue(a.CreatedAt)

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
