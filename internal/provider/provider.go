package provider

import (
	"context"
	"net/url"
	"os"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// Ensure LaravelForgeProvider satisfies the provider.Provider interface.
var _ provider.Provider = (*LaravelForgeProvider)(nil)

// LaravelForgeProvider is the provider implementation.
type LaravelForgeProvider struct {
	// version is set to the release version on build, or "dev" for local builds.
	version string
}

// LaravelForgeProviderModel maps provider schema data to a Go type.
type LaravelForgeProviderModel struct {
	Token    types.String `tfsdk:"token"`
	Endpoint types.String `tfsdk:"endpoint"`
}

// New returns a function that instantiates the provider.
func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &LaravelForgeProvider{version: version}
	}
}

func (p *LaravelForgeProvider) Metadata(_ context.Context, _ provider.MetadataRequest, resp *provider.MetadataResponse) {
	resp.TypeName = "laravelforge"
	resp.Version = p.version
}

func (p *LaravelForgeProvider) Schema(_ context.Context, _ provider.SchemaRequest, resp *provider.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manage [Laravel Forge](https://forge.laravel.com) using its [organization-scoped API](https://laravel.com/forge/docs/api-reference/introduction). " +
			"Choose an organization slug for each scoped resource or data source. Use `FORGE_TOKEN` to supply a token with access to the operations you need. " +
			"Explicit provider arguments override environment variables.\n\n" +
			"Review the [migration guide](https://github.com/kirchDev/terraform-provider-laravelforge/blob/main/MIGRATION.md) before upgrading. " +
			"Sensitive values are stored in state. Protect your state backend and saved plans. " +
			"Write-only inputs require OpenTofu or Terraform 1.11 or later.",
		Attributes: map[string]schema.Attribute{
			"token": schema.StringAttribute{
				MarkdownDescription: "Laravel Forge API token. May also be set via the `FORGE_TOKEN` environment variable.",
				Optional:            true,
				Sensitive:           true,
			},
			"endpoint": schema.StringAttribute{
				MarkdownDescription: "Base URL of the Forge API, without `/api`, credentials, query or fragment. Defaults to `https://forge.laravel.com`. May also be set via `FORGE_ENDPOINT`. Only use trusted endpoints because requests carry your API token.",
				Optional:            true,
			},
		},
	}
}

func (p *LaravelForgeProvider) Configure(ctx context.Context, req provider.ConfigureRequest, resp *provider.ConfigureResponse) {
	var config LaravelForgeProviderModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}

	if config.Endpoint.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("endpoint"),
			"Unknown Forge API endpoint",
			"Provide a known endpoint or omit the argument to use FORGE_ENDPOINT or the default Forge address.",
		)
		return
	}

	if config.Token.IsUnknown() {
		resp.Diagnostics.AddAttributeError(
			path.Root("token"),
			"Unknown Forge API token",
			"The provider cannot create the Forge API client because the token is unknown. "+
				"Set the value statically in the configuration or via the FORGE_TOKEN environment variable.",
		)
		return
	}

	// Env vars are the default; explicit config wins.
	token := os.Getenv("FORGE_TOKEN")
	if !config.Token.IsNull() {
		token = config.Token.ValueString()
	}

	endpoint := os.Getenv("FORGE_ENDPOINT")
	if !config.Endpoint.IsNull() {
		endpoint = config.Endpoint.ValueString()
	}

	if token == "" {
		resp.Diagnostics.AddAttributeError(
			path.Root("token"),
			"Missing Forge API token",
			"Set the provider `token` argument or the FORGE_TOKEN environment variable.",
		)
		return
	}

	if endpoint != "" {
		base, err := url.Parse(endpoint)
		if err != nil || (base.Scheme != "https" && base.Scheme != "http") || base.Hostname() == "" || base.User != nil || strings.ContainsAny(endpoint, "?#") {
			resp.Diagnostics.AddAttributeError(
				path.Root("endpoint"),
				"Invalid Forge API endpoint",
				"Provide an absolute HTTP or HTTPS base URL without credentials, a query string or a fragment.",
			)
			return
		}
	}

	c := client.New(endpoint, token)
	resp.DataSourceData = c
	resp.ResourceData = c
}

func (p *LaravelForgeProvider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		NewDaemonResource,
		NewDatabasePasswordResource,
		NewDatabaseResource,
		NewDatabaseUserResource,
		NewFirewallRuleResource,
		NewLoadBalancerSiteResource,
		NewMonitorResource,
		NewNginxTemplateResource,
		NewOrgRoleResource,
		NewOrgServerCredentialResource,
		NewOrgServerCredentialVpcResource,
		NewOrgStorageProviderResource,
		NewOrgTeamInviteResource,
		NewOrgTeamMemberResource,
		NewOrgTeamRecipeShareResource,
		NewOrgTeamServerCredentialShareResource,
		NewOrgTeamServerShareResource,
		NewRecipeResource,
		NewRedirectRuleOrderResource,
		NewRedirectRuleResource,
		NewSSLCertificateResource,
		NewScheduledJobResource,
		NewSecurityRuleResource,
		NewServerArchiveResource,
		NewServerBackgroundProcessResource,
		NewServerBackupConfigurationResource,
		NewServerNetworkResource,
		NewServerPHPCLIVersionResource,
		NewServerPHPFpmConfigResource,
		NewServerPHPMaxExecutionTimeResource,
		NewServerPhpCliConfigResource,
		NewServerPhpMaxUploadSizeResource,
		NewServerPhpOpcacheResource,
		NewServerPhpPoolConfigResource,
		NewServerPhpSiteVersionResource,
		NewServerPhpVersionResource,
		NewServerResource,
		NewServerSSHKeyResource,
		NewSiteComposerCredentialResource,
		NewSiteDeployHookResource,
		NewSiteDeployKeyResource,
		NewSiteDeployScriptResource,
		NewSiteDomainNginxResource,
		NewSiteDomainResource,
		NewSiteEnvironmentResource,
		NewSiteGitResource,
		NewSiteHealthcheckResource,
		NewSiteHeartbeatResource,
		NewSiteHorizonResource,
		NewSiteInertiaResource,
		NewSiteLaravelMaintenanceResource,
		NewSiteLaravelSchedulerResource,
		NewSiteLoadBalancingResource,
		NewSiteNginxResource,
		NewSiteNpmCredentialResource,
		NewSiteOctaneResource,
		NewSitePulseResource,
		NewSitePushToDeployResource,
		NewSiteResource,
		NewSiteReverbResource,
		NewSiteScheduledJobResource,
		NewTeamResource,
		NewWebhookResource,
		NewWorkerResource,
	}
}

func (p *LaravelForgeProvider) DataSources(_ context.Context) []func() datasource.DataSource {
	sources := []func() datasource.DataSource{
		NewCredentialDataSource,
		NewCurrentUserDataSource,
		NewDaemonDataSource,
		NewDatabaseDataSource,
		NewDatabaseUserDataSource,
		NewFirewallRuleDataSource,
		NewForgeRecipeDataSource,
		NewMonitorDataSource,
		NewNginxTemplateDataSource,
		NewOrgRecipeRunDataSource,
		NewOrgRoleDataSource,
		NewOrgRolePermissionDataSource,
		NewOrgServerCredentialDataSource,
		NewOrgServerCredentialLookupDataSource,
		NewOrgServerCredentialVpcDataSource,
		NewOrgSiteLookupDataSource,
		NewOrgStorageProviderDataSource,
		NewOrgTeamInviteDataSource,
		NewOrgTeamMemberDataSource,
		NewOrgTeamRecipeShareDataSource,
		NewOrgTeamServerCredentialShareDataSource,
		NewOrgTeamServerShareDataSource,
		NewOrganizationDataSource,
		NewPermissionDataSource,
		NewPredefinedRoleDataSource,
		NewProviderDataSource,
		NewProviderRegionDataSource,
		NewProviderRegionSizeDataSource,
		NewProviderSizeDataSource,
		NewRecipeDataSource,
		NewRedirectRuleDataSource,
		NewRedirectRulesExportDataSource,
		NewRegionDataSource,
		NewSSLCertificateDataSource,
		NewScheduledJobDataSource,
		NewScheduledJobOutputDataSource,
		NewSecurityRuleDataSource,
		NewServerArchiveDataSource,
		NewServerBackgroundProcessDataSource,
		NewServerBackgroundProcessLogDataSource,
		NewServerBackupConfigurationDataSource,
		NewServerBackupInstanceDataSource,
		NewServerDataSource,
		NewServerEventDataSource,
		NewServerEventOutputDataSource,
		NewServerKeyDataSource,
		NewServerLogDataSource,
		NewServerNetworkDataSource,
		NewServerNetworkInfoDataSource,
		NewServerPHPCLIVersionDataSource,
		NewServerPHPFpmConfigDataSource,
		NewServerPHPMaxExecutionTimeDataSource,
		NewServerPhpCliConfigDataSource,
		NewServerPhpMaxUploadSizeDataSource,
		NewServerPhpOpcacheDataSource,
		NewServerPhpPoolConfigDataSource,
		NewServerPhpSiteVersionDataSource,
		NewServerPhpVersionDataSource,
		NewServerSSHKeyDataSource,
		NewSiteApplicationLogDataSource,
		NewSiteCommandDataSource,
		NewSiteCommandOutputDataSource,
		NewSiteComposerCredentialDataSource,
		NewSiteDataSource,
		NewSiteDeployHookDataSource,
		NewSiteDeployKeyDataSource,
		NewSiteDeployScriptDataSource,
		NewSiteDeploymentDataSource,
		NewSiteDeploymentLogDataSource,
		NewSiteDeploymentStatusDataSource,
		NewSiteDomainConfigurationDataSource,
		NewSiteDomainDataSource,
		NewSiteDomainNginxDataSource,
		NewSiteEnvironmentDataSource,
		NewSiteHealthcheckDataSource,
		NewSiteHeartbeatDataSource,
		NewSiteHorizonDataSource,
		NewSiteInertiaDataSource,
		NewSiteLaravelMaintenanceDataSource,
		NewSiteLaravelSchedulerDataSource,
		NewSiteLoadBalancingDataSource,
		NewSiteNginxAccessLogDataSource,
		NewSiteNginxDataSource,
		NewSiteNginxErrorLogDataSource,
		NewSiteNpmCredentialDataSource,
		NewSiteOctaneDataSource,
		NewSitePulseDataSource,
		NewSiteReverbDataSource,
		NewSiteScheduledJobDataSource,
		NewSiteScheduledJobOutputDataSource,
		NewTeamDataSource,
		NewWebhookDataSource,
		NewWorkerDataSource,
	}
	return append(sources, collectionDataSources()...)
}
