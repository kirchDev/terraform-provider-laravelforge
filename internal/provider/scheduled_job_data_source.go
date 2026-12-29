package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*scheduledJobDataSource)(nil)

// NewScheduledJobDataSource reads one server-scoped scheduled job.
func NewScheduledJobDataSource() datasource.DataSource { return &scheduledJobDataSource{} }

type scheduledJobDataSource struct {
	client *client.Client
	site   bool
}

type scheduledJobAttributes struct {
	Name        *string `json:"name"`
	Command     string  `json:"command"`
	Status      string  `json:"status"`
	User        string  `json:"user"`
	Frequency   string  `json:"frequency"`
	Cron        *string `json:"cron"`
	NextRunTime *string `json:"next_run_time"`
	CreatedAt   *string `json:"created_at"`
	UpdatedAt   *string `json:"updated_at"`
}

type scheduledJobModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Command      types.String `tfsdk:"command"`
	Status       types.String `tfsdk:"status"`
	User         types.String `tfsdk:"user"`
	Frequency    types.String `tfsdk:"frequency"`
	Cron         types.String `tfsdk:"cron"`
	NextRunTime  types.String `tfsdk:"next_run_time"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (job *scheduledJobModel) read(ctx context.Context, c *client.Client, siteID types.Int64) error {
	path := fmt.Sprintf("%s/%d", scheduledJobsPath(job.Organization, job.ServerID, siteID), job.ID.ValueInt64())
	var a scheduledJobAttributes
	item, err := readTypedResource(ctx, c, path, "scheduledJobs")
	if err != nil {
		return err
	}
	if err := item.Decode(&a); err != nil {
		return err
	}
	if err = validateProcessRead(item.ID, job.ID, a.Command != "" && a.User != "" && a.Frequency != "" && a.Status != ""); err != nil {
		return err
	}
	job.Name = types.StringPointerValue(a.Name)
	job.Command = types.StringValue(a.Command)
	job.Status = types.StringValue(a.Status)
	job.User = types.StringValue(a.User)
	job.Frequency = types.StringValue(a.Frequency)
	job.Cron = types.StringPointerValue(a.Cron)
	job.NextRunTime = types.StringPointerValue(a.NextRunTime)
	job.CreatedAt = types.StringPointerValue(a.CreatedAt)
	job.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
	return nil
}

func (d *scheduledJobDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + scheduledJobSuffix(d.site)
}

func (d *scheduledJobDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"organization":  schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true},
		"server_id":     schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the server running the job.", Required: true},
		"id":            schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the scheduled job.", Required: true},
		"name":          schema.StringAttribute{MarkdownDescription: "Optional display name of the job.", Computed: true},
		"command":       schema.StringAttribute{MarkdownDescription: "Command executed on the server.", Computed: true},
		"status":        schema.StringAttribute{MarkdownDescription: "Current provisioning status of the job.", Computed: true},
		"user":          schema.StringAttribute{MarkdownDescription: "System account that runs the command.", Computed: true},
		"frequency":     schema.StringAttribute{MarkdownDescription: "Schedule label as returned by Forge, such as `Nightly` or `Custom`.", Computed: true},
		"cron":          schema.StringAttribute{MarkdownDescription: "Cron expression for this schedule.", Computed: true},
		"next_run_time": schema.StringAttribute{MarkdownDescription: "Time of the next scheduled run, if available.", Computed: true},
		"created_at":    schema.StringAttribute{MarkdownDescription: "Creation timestamp, if available.", Computed: true},
		"updated_at":    schema.StringAttribute{MarkdownDescription: "Last update timestamp, if available.", Computed: true},
	}
	scope := "server"
	if d.site {
		attrs["site_id"] = schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Numeric ID of the site that owns this job.", Required: true}
		scope = "site"
	}
	resp.Schema = schema.Schema{Attributes: attrs, MarkdownDescription: "Reads one Laravel Forge scheduled job by ID on a " + scope + ". Forge omits heartbeat creation settings from this response."}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *scheduledJobDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *scheduledJobDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var job siteScheduledJobDataSourceModel
	var model any = &job.scheduledJobModel
	if d.site {
		model = &job
	}
	resp.Diagnostics.Append(req.Config.Get(ctx, model)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := job.read(ctx, d.client, job.SiteID); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge scheduled job", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, model)...)
}
