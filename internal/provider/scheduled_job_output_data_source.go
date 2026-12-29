package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*scheduledJobOutputDataSource)(nil)

// NewScheduledJobOutputDataSource reads the output of one server job.
func NewScheduledJobOutputDataSource() datasource.DataSource { return &scheduledJobOutputDataSource{} }

type scheduledJobOutputDataSource struct {
	client *client.Client
	site   bool
}

type scheduledJobOutputModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	JobID        types.Int64  `tfsdk:"scheduled_job_id"`
	Output       types.String `tfsdk:"output"`
}

func (d *scheduledJobOutputDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + scheduledJobSuffix(d.site) + "_output"
}

func (d *scheduledJobOutputDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"organization":     schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
		"server_id":        schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the server running the job.", Required: true},
		"scheduled_job_id": schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the scheduled job.", Required: true},
		"output":           schema.StringAttribute{MarkdownDescription: "Job output, which may contain secrets. Protect access to the state file.", Computed: true, Sensitive: true},
	}
	scope := "server"
	if d.site {
		attrs["site_id"] = schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the site that owns this job.", Required: true}
		scope = "site"
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "Reads the output of an individual Laravel Forge " + scope + " job without running the command."}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *scheduledJobOutputDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *scheduledJobOutputDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var job siteScheduledJobOutputModel
	var model any = &job.scheduledJobOutputModel
	if d.site {
		model = &job
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	path := fmt.Sprintf("%s/%d/output", scheduledJobsPath(job.Organization, job.ServerID, job.SiteID), job.JobID.ValueInt64())
	var attrs struct {
		Output *string `json:"output"`
	}
	if _, err := d.client.Get(ctx, path, &attrs); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge scheduled job output", err.Error())
		return
	}
	if attrs.Output == nil {
		resp.Diagnostics.AddError("Unable to read Forge scheduled job output", "The Forge response omitted the job output.")
		return
	}
	job.Output = types.StringValue(*attrs.Output)
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}
