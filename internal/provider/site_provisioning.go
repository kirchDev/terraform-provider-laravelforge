package provider

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// These values are request-only. Keep them intact across refreshes and clear
// the two write-only values immediately after assembling the POST body.
type siteProvisioning struct {
	DomainMode                         types.String `tfsdk:"domain_mode"`
	WWWRedirectType                    types.String `tfsdk:"www_redirect_type"`
	IsolatedUser                       types.String `tfsdk:"isolated_user"`
	NginxTemplateID                    types.Int64  `tfsdk:"nginx_template_id"`
	SourceControlProviderID            types.Int64  `tfsdk:"source_control_provider_id"`
	DatabaseID                         types.Int64  `tfsdk:"database_id"`
	DatabaseUserID                     types.Int64  `tfsdk:"database_user_id"`
	StatamicSetup                      types.String `tfsdk:"statamic_setup"`
	StatamicStarterKit                 types.String `tfsdk:"statamic_starter_kit"`
	StatamicSuperUserEmail             types.String `tfsdk:"statamic_super_user_email"`
	StatamicSuperUserPasswordWO        types.String `tfsdk:"statamic_super_user_password_wo"`
	StatamicSuperUserPasswordWOVersion types.Int64  `tfsdk:"statamic_super_user_password_wo_version"`
	InstallComposerDependencies        types.Bool   `tfsdk:"install_composer_dependencies"`
	GenerateDeployKey                  types.Bool   `tfsdk:"generate_deploy_key"`
	PublicDeployKey                    types.String `tfsdk:"public_deploy_key"`
	PrivateDeployKeyWO                 types.String `tfsdk:"private_deploy_key_wo"`
	PrivateDeployKeyWOVersion          types.Int64  `tfsdk:"private_deploy_key_wo_version"`
	FrontendPackageManager             types.String `tfsdk:"frontend_package_manager"`
	FrontendBuildCommand               types.String `tfsdk:"frontend_build_command"`
	NuxtNextMode                       types.String `tfsdk:"nuxt_next_mode"`
	NuxtNextPort                       types.Int64  `tfsdk:"nuxt_next_port"`
}

func (m *siteProvisioning) clearSecrets() {
	m.PrivateDeployKeyWO = types.StringNull()
	m.StatamicSuperUserPasswordWO = types.StringNull()
}

func (m siteProvisioning) creationOptions() map[string]attr.Value {
	return map[string]attr.Value{
		"domain_mode":                   m.DomainMode,
		"www_redirect_type":             m.WWWRedirectType,
		"isolated_user":                 m.IsolatedUser,
		"nginx_template_id":             m.NginxTemplateID,
		"database_id":                   m.DatabaseID,
		"database_user_id":              m.DatabaseUserID,
		"statamic_setup":                m.StatamicSetup,
		"statamic_starter_kit":          m.StatamicStarterKit,
		"statamic_super_user_email":     m.StatamicSuperUserEmail,
		"install_composer_dependencies": m.InstallComposerDependencies,
		"generate_deploy_key":           m.GenerateDeployKey,
		"public_deploy_key":             m.PublicDeployKey,
		"frontend_package_manager":      m.FrontendPackageManager,
		"frontend_build_command":        m.FrontendBuildCommand,
		"nuxt_next_mode":                m.NuxtNextMode,
		"nuxt_next_port":                m.NuxtNextPort,
	}
}

func (m siteResourceModel) createBody() (map[string]any, error) {
	fields := m.creationOptions()
	maps.Copy(fields, map[string]attr.Value{
		"name": m.Name, "type": m.Type, "php_version": m.PHPVersion, "web_directory": m.WebDirectory, "root_directory": m.RootDirectory,
		"allow_wildcard_subdomains": m.AllowWildcardSubdomains, "is_isolated": m.IsIsolated, "zero_downtime_deployments": m.ZeroDowntimeDeployments,
		"source_control_provider": m.SourceControlProvider, "source_control_provider_id": m.SourceControlProviderID, "repository": m.Repository, "branch": m.Branch,
		"push_to_deploy": m.PushToDeploy, "tags": m.Tags,
		"statamic_super_user_password": m.StatamicSuperUserPasswordWO, "private_deploy_key": m.PrivateDeployKeyWO,
	})
	body, err := requestFields(fields)
	if err != nil {
		return nil, err
	}
	if configured(m.SharedPaths) {
		paths := m.SharedPaths.Elements()
		shared := make([]map[string]string, 0, len(paths))
		for _, from := range slices.Sorted(maps.Keys(paths)) {
			to, ok := paths[from].(types.String)
			if !ok || !configured(to) || from == "" || to.ValueString() == "" {
				return nil, fmt.Errorf("each shared path needs a source and target")
			}
			shared = append(shared, map[string]string{"from": from, "to": to.ValueString()})
		}
		body["shared_paths"] = shared
	}
	return body, nil
}

func (m siteResourceModel) updateFields() map[string]attr.Value {
	return map[string]attr.Value{
		"root_path": m.RootDirectory, "directory": m.WebDirectory, "type": m.Type,
		"php_version": m.PHPVersion, "push_to_deploy": m.PushToDeploy,
		"repository_branch": m.Branch, "deployment_retention": m.DeploymentRetention,
	}
}

func (m siteResourceModel) creationBaseline() map[string]attr.Value {
	fields := m.creationOptions()
	fields["private_deploy_key_wo_version"] = m.PrivateDeployKeyWOVersion
	fields["statamic_super_user_password_wo_version"] = m.StatamicSuperUserPasswordWOVersion
	return fields
}

func (m siteResourceModel) replaceFields() map[string]attr.Value {
	return map[string]attr.Value{
		"organization": m.Organization, "server_id": m.ServerID, "name": m.Name,
		"is_isolated": m.IsIsolated, "zero_downtime_deployments": m.ZeroDowntimeDeployments,
		"allow_wildcard_subdomains": m.AllowWildcardSubdomains, "shared_paths": m.SharedPaths, "tags": m.Tags,
	}
}

var isolatedUserPattern = regexp.MustCompile(`^[a-z][-a-z0-9_]{0,31}$`)
var directoryWhitespace = regexp.MustCompile(`\s`)

func validateWriteOnlyPair(d *diag.Diagnostics, name string, value types.String, version types.Int64) {
	if value.IsUnknown() || version.IsUnknown() {
		return
	}
	if value.IsNull() != version.IsNull() || configured(version) && (version.ValueInt64() < 1 || value.ValueString() == "") {
		d.AddAttributeError(path.Root(name), "Invalid write-only setting", "Supply a nonempty "+name+" and a positive "+name+"_version together.")
	}
}

func (m siteResourceModel) validate(d *diag.Diagnostics, creating bool) {
	m.validateSettings(d, creating)
	m.validateKeys(d)
}

func (m siteResourceModel) validateSettings(d *diag.Diagnostics, creating bool) {
	if creating && (m.Name.IsNull() || configured(m.Name) && strings.TrimSpace(m.Name.ValueString()) == "") {
		d.AddAttributeError(path.Root("name"), "Site name required", "Set a site name before creating or replacing this site.")
	}
	enumDiagnostic(d, "type", m.Type, "laravel", "symfony", "statamic", "wordpress", "phpmyadmin", "php", "nextjs", "nuxtjs", "static-html", "other", "custom")
	enumDiagnostic(d, "www_redirect_type", m.WWWRedirectType, "from-www", "to-www", "none")
	checkPHPVersion(d, m.PHPVersion)
	checkSiteGit(d, m.SourceControlProvider, m.Repository, m.Branch, false)
	if configured(m.DeploymentRetention) && (m.DeploymentRetention.ValueInt64() < 1 || m.DeploymentRetention.ValueInt64() > 100) {
		d.AddAttributeError(path.Root("deployment_retention"), "Invalid release retention", "Choose between 1 and 100 retained releases.")
	}
	if configured(m.IsolatedUser) && !isolatedUserPattern.MatchString(m.IsolatedUser.ValueString()) {
		d.AddAttributeError(path.Root("isolated_user"), "Invalid isolated user", "Use up to 32 lowercase letters, digits, hyphens or underscores, starting with a letter.")
	}
	for name, v := range map[string]types.String{"root_directory": m.RootDirectory, "web_directory": m.WebDirectory} {
		if creating && configured(v) && (v.ValueString() == "" || directoryWhitespace.MatchString(v.ValueString())) {
			d.AddAttributeError(path.Root(name), "Invalid site directory", "Provide a nonempty path without whitespace.")
		}
	}
	for from, value := range m.SharedPaths.Elements() {
		if from == "" || value.IsNull() || configured(value) && value.(types.String).ValueString() == "" {
			d.AddAttributeError(path.Root("shared_paths"), "Invalid shared path", "Each shared path needs a nonempty source and target.")
		}
	}
}

func (m siteProvisioning) validateKeys(d *diag.Diagnostics) {
	// An attribute diagnostic can quote the source line containing the secret.
	var pairs diag.Diagnostics
	validateWriteOnlyPair(&pairs, "private_deploy_key_wo", m.PrivateDeployKeyWO, m.PrivateDeployKeyWOVersion)
	validateWriteOnlyPair(&pairs, "statamic_super_user_password_wo", m.StatamicSuperUserPasswordWO, m.StatamicSuperUserPasswordWOVersion)
	for _, issue := range pairs.Errors() {
		d.AddError(issue.Summary(), issue.Detail())
	}
	if !m.PrivateDeployKeyWO.IsUnknown() && !m.PublicDeployKey.IsUnknown() && !m.GenerateDeployKey.IsUnknown() {
		supplied := configured(m.PrivateDeployKeyWO)
		if supplied != configured(m.PublicDeployKey) || supplied != m.GenerateDeployKey.ValueBool() || supplied && strings.TrimSpace(m.PublicDeployKey.ValueString()) == "" {
			d.AddAttributeError(path.Root("generate_deploy_key"), "Incomplete deployment key", "At creation Forge uses an existing key pair. Set generate_deploy_key to true with public_deploy_key, private_deploy_key_wo and its version, or omit the keys and leave this flag disabled.")
		}
	}
}

// Validate the supplied pairs together, before ignore_changes can retain a
// previous revision independently of its write-only value.
func (r *siteResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config siteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		config.validateKeys(&resp.Diagnostics)
	}
}

// The update API accepts neither the name nor the zero-downtime setting. Match
// RequiresReplaceIfConfigured and name what is lost with the existing site.
func warnSiteReplacement(d *diag.Diagnostics, name string, config, plan, prior attr.Value) {
	if config.IsNull() || plan.Equal(prior) {
		return
	}
	d.AddAttributeWarning(path.Root(name), "Existing site will be deleted",
		"Forge cannot change "+name+" on an existing site. Applying this plan deletes the site with its deployments, certificates and environment file, then creates a new one. "+
			"To keep the site, set "+name+" to the value in Forge or remove the argument. Set prevent_destroy = true in the lifecycle block to block plans that would delete it.")
}

func (r *siteResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config, plan, prior siteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	creating := req.State.Raw.IsNull()
	if !creating {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !creating {
		warnSiteReplacement(&resp.Diagnostics, "name", config.Name, plan.Name, prior.Name)
		warnSiteReplacement(&resp.Diagnostics, "zero_downtime_deployments", config.ZeroDowntimeDeployments, plan.ZeroDowntimeDeployments, prior.ZeroDowntimeDeployments)
		old := prior.replaceFields()
		for name, value := range config.replaceFields() {
			if configured(value) && !value.Equal(old[name]) {
				creating = true
			}
		}
		old = prior.creationBaseline()
		for name, value := range config.creationBaseline() {
			if !configured(value) || value.Equal(old[name]) {
				continue
			}
			if old[name].IsNull() {
				resp.Diagnostics.AddAttributeWarning(path.Root(name), "Recording a creation setting", "Forge omits this value from reads. This first configuration records a local baseline without modifying the existing site.")
				continue
			}
			resp.RequiresReplace.Append(path.Root(name))
			creating = true
		}
		if !creating && config.gitChanged(prior) {
			checkSiteGit(&resp.Diagnostics, config.SourceControlProvider, config.Repository, config.Branch, true)
			if prior.Repository.IsNull() {
				resp.Diagnostics.AddError("Site has no repository", "Forge requires a site without a repository to be recreated before connecting one. Plan an explicit replacement if you intend to recreate this site.")
			}
		}
	}
	config.validateSettings(&resp.Diagnostics, creating)
	if creating {
		config.validateKeys(&resp.Diagnostics)
	}
}
