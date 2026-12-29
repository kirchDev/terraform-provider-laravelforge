package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var _ datasource.DataSourceWithConfigure = (*siteDataSource)(nil)

// NewSiteDataSource reads an organization-scoped site by ID.
func NewSiteDataSource() datasource.DataSource { return &siteDataSource{suffix: "_site"} }

type siteDataSource struct {
	client *client.Client
	suffix string
}

type siteDataSourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ID           types.Int64  `tfsdk:"id"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	siteFields
	IncludeSensitive types.Bool   `tfsdk:"include_sensitive"`
	DeploymentScript types.String `tfsdk:"deployment_script"`
	DeploymentURL    types.String `tfsdk:"deployment_url"`
	HealthcheckURL   types.String `tfsdk:"healthcheck_url"`
}

func (d *siteDataSource) Metadata(_ context.Context, req datasource.MetadataRequest, resp *datasource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + d.suffix
}

func (d *siteDataSource) Schema(ctx context.Context, _ datasource.SchemaRequest, resp *datasource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Reads a site by organization and ID, including its repository, deployment settings and tags. Sensitive URLs and deployment scripts are excluded by default.",
		Attributes: map[string]schema.Attribute{
			"organization":              schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug."},
			"id":                        schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "Site ID."},
			"server_id":                 schema.Int64Attribute{Computed: true, MarkdownDescription: "Hosting server ID, if present in the site relationships."},
			"include_sensitive":         schema.BoolAttribute{Optional: true, MarkdownDescription: "Opt in to storing sensitive deployment and healthcheck values in state. Protect access to that state."},
			"deployment_script":         schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Deployment script if include_sensitive is enabled."},
			"deployment_url":            schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Deployment hook URL if include_sensitive is enabled."},
			"healthcheck_url":           schema.StringAttribute{Computed: true, Sensitive: true, MarkdownDescription: "Healthcheck URL if include_sensitive is enabled."},
			"name":                      schema.StringAttribute{MarkdownDescription: "Primary site domain.", Computed: true},
			"type":                      schema.StringAttribute{MarkdownDescription: "Site type, such as laravel, wordpress, php or static-html.", Computed: true},
			"php_version":               schema.StringAttribute{MarkdownDescription: "PHP version key. Forge may omit this value in the site response.", Computed: true},
			"root_directory":            schema.StringAttribute{MarkdownDescription: "Project root.", Computed: true},
			"web_directory":             schema.StringAttribute{MarkdownDescription: "Directory served by Nginx.", Computed: true},
			"status":                    schema.StringAttribute{MarkdownDescription: "Site provisioning status.", Computed: true},
			"url":                       schema.StringAttribute{MarkdownDescription: "Site URL.", Computed: true},
			"user":                      schema.StringAttribute{MarkdownDescription: "Operating system user that owns the site.", Computed: true},
			"https":                     schema.BoolAttribute{MarkdownDescription: "Whether HTTPS is enabled.", Computed: true},
			"aliases":                   schema.ListAttribute{MarkdownDescription: "Aliases in Forge order. Structured entries are preserved as JSON strings.", Computed: true, ElementType: types.StringType},
			"deployment_status":         schema.StringAttribute{MarkdownDescription: "Most recent deployment status.", Computed: true},
			"push_to_deploy":            schema.BoolAttribute{MarkdownDescription: "Whether a push to the configured branch triggers a deployment. Maps to quick_deploy on read.", Computed: true},
			"is_isolated":               schema.BoolAttribute{MarkdownDescription: "Whether the site has a dedicated operating system user.", Computed: true},
			"shared_paths":              schema.MapAttribute{MarkdownDescription: "Shared source paths mapped to target paths in a zero-downtime release.", Computed: true, ElementType: types.StringType},
			"source_control_provider":   schema.StringAttribute{MarkdownDescription: "Source control provider, such as github, gitlab, bitbucket, gitlab-custom or custom.", Computed: true},
			"repository":                schema.StringAttribute{MarkdownDescription: "Repository slug or custom Git SSH URL. Never embed credentials.", Computed: true},
			"repository_url":            schema.StringAttribute{MarkdownDescription: "Repository URL returned by Forge with URL credentials and query parameters removed.", Computed: true},
			"repository_status":         schema.StringAttribute{MarkdownDescription: "Status of the repository connection.", Computed: true},
			"branch":                    schema.StringAttribute{MarkdownDescription: "Repository branch.", Computed: true},
			"database":                  schema.StringAttribute{MarkdownDescription: "Database name returned by Forge.", Computed: true},
			"maintenance_mode":          schema.BoolAttribute{MarkdownDescription: "Whether maintenance mode is enabled.", Computed: true},
			"maintenance_status":        schema.StringAttribute{MarkdownDescription: "Pending maintenance mode transition.", Computed: true},
			"zero_downtime_deployments": schema.BoolAttribute{MarkdownDescription: "Whether the site uses zero-downtime deployments.", Computed: true},
			"deployment_retention":      schema.Int64Attribute{MarkdownDescription: "Number of releases to retain for zero-downtime deployments, from 1 through 100.", Computed: true},
			"allow_wildcard_subdomains": schema.BoolAttribute{MarkdownDescription: "Whether wildcard subdomains are allowed.", Computed: true},
			"app_type":                  schema.StringAttribute{MarkdownDescription: "Detected application type.", Computed: true},
			"uses_envoyer":              schema.BoolAttribute{MarkdownDescription: "Whether Envoyer manages deployments.", Computed: true},
			"created_at":                schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":                schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
			"tags":                      schema.SetAttribute{MarkdownDescription: "Site tag names.", Computed: true, ElementType: types.StringType},
		},
	}
	describeDataSourceAccess(ctx, d, resp)
}

func (d *siteDataSource) Configure(_ context.Context, req datasource.ConfigureRequest, resp *datasource.ConfigureResponse) {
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

func (d *siteDataSource) Read(ctx context.Context, req datasource.ReadRequest, resp *datasource.ReadResponse) {
	var data siteDataSourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, item, server, err := readSite(ctx, d.client, data.Organization, types.Int64Null(), data.ID, true)
	if err == nil {
		err = data.set(ctx, item, a)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge site", err.Error())
		return
	}
	data.ServerID = server
	if data.IncludeSensitive.ValueBool() {
		data.DeploymentScript = types.StringPointerValue(a.DeploymentScript)
		data.DeploymentURL = types.StringPointerValue(a.DeploymentURL)
		data.HealthcheckURL = types.StringPointerValue(a.HealthcheckURL)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}
