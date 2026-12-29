package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*serverBackgroundProcessLogDataSource)(nil)

// NewServerBackgroundProcessLogDataSource reads the log of a single process.
func NewServerBackgroundProcessLogDataSource() datasource.DataSource {
	return &serverBackgroundProcessLogDataSource{}
}

type serverBackgroundProcessLogDataSource struct{ client *client.Client }

type serverBackgroundProcessLogModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ProcessID    types.Int64  `tfsdk:"background_process_id"`
	Content      types.String `tfsdk:"content"`
}

func (d *serverBackgroundProcessLogDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_server_background_process_log"
}

func (d *serverBackgroundProcessLogDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a Laravel Forge background process log without clearing it.",
		Attributes: map[string]schema.Attribute{
			"organization":          schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
			"server_id":             schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the server running the process.", Required: true},
			"background_process_id": schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the background process.", Required: true},
			"content": schema.StringAttribute{
				MarkdownDescription: "Log content, which may contain secrets. Protect access to the state file.",
				Computed:            true,
				Sensitive:           true,
			},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *serverBackgroundProcessLogDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *serverBackgroundProcessLogDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data serverBackgroundProcessLogModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d/log", backgroundProcessesPath(data.Organization, data.ServerID), data.ProcessID.ValueInt64())
	var attrs struct {
		Content *string `json:"content"`
	}
	if _, err := d.client.Get(ctx, itemPath, &attrs); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge background process log", err.Error())
		return
	}
	if attrs.Content == nil {
		resp.Diagnostics.AddError("Unable to read Forge background process log", "The Forge response omitted the log content.")
		return
	}
	data.Content = types.StringValue(*attrs.Content)
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
