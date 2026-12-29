package provider

import (
	"context"
	"fmt"
	"maps"
	"net/http"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/mapplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*siteResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*siteResource)(nil)
	_ resource.ResourceWithImportState    = (*siteResource)(nil)
)

// NewSiteResource returns a new laravelforge_site resource.
func NewSiteResource() resource.Resource { return &siteResource{} }

type siteResource struct{ client *client.Client }

type siteResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	ID           types.Int64  `tfsdk:"id"`
	siteFields
	siteProvisioning
}

func (r *siteResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site"
}

func (r *siteResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Laravel Forge site. Import with organization/server_id/site_id. Type, paths, PHP, push-to-deploy, branch, Git connection and deployment retention support in-place changes. Changing recorded creation settings such as the site name, isolation or shared paths requires replacement. Forge omits some provisioning settings during import. Their first explicit values establish a local baseline. Use one owner for Git and push-to-deploy settings.",
		Attributes: map[string]schema.Attribute{
			"organization":                    schema.StringAttribute{Validators: segmentValidators(), Required: true, MarkdownDescription: "Organization slug.", PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"server_id":                       schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, MarkdownDescription: "ID of the hosting server.", PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}},
			"id":                              schema.Int64Attribute{Computed: true, MarkdownDescription: "Site ID.", PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"name":                            schema.StringAttribute{MarkdownDescription: "Site domain. Required when creating or replacing the site. Changing the name replaces the site.", Computed: true, Optional: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIfConfigured()}},
			"type":                            schema.StringAttribute{MarkdownDescription: "Site type, such as laravel, wordpress, php or static-html. Updated in place.", Required: true},
			"php_version":                     schema.StringAttribute{MarkdownDescription: "PHP version key. Forge may omit this value in the site response.", Computed: true, Optional: true},
			"root_directory":                  schema.StringAttribute{MarkdownDescription: "Project root, sent as root_path when updating.", Computed: true, Optional: true},
			"web_directory":                   schema.StringAttribute{MarkdownDescription: "Directory served by Nginx, sent as directory when updating.", Computed: true, Optional: true},
			"status":                          schema.StringAttribute{MarkdownDescription: "Site provisioning status.", Computed: true},
			"url":                             schema.StringAttribute{MarkdownDescription: "Site URL.", Computed: true},
			"user":                            schema.StringAttribute{MarkdownDescription: "Operating system user that owns the site.", Computed: true},
			"https":                           schema.BoolAttribute{MarkdownDescription: "Whether HTTPS is enabled.", Computed: true},
			"aliases":                         schema.ListAttribute{MarkdownDescription: "Aliases in Forge order. Structured entries are preserved as JSON strings.", Computed: true, ElementType: types.StringType},
			"deployment_status":               schema.StringAttribute{MarkdownDescription: "Most recent deployment status.", Computed: true},
			"push_to_deploy":                  schema.BoolAttribute{MarkdownDescription: "Whether a push to the configured branch triggers a deployment. Maps to quick_deploy on read.", Computed: true, Optional: true},
			"is_isolated":                     schema.BoolAttribute{MarkdownDescription: "Whether the site has a dedicated operating system user.", Computed: true, Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured()}},
			"shared_paths":                    schema.MapAttribute{MarkdownDescription: "Shared source paths mapped to target paths in a zero-downtime release.", Computed: true, Optional: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Map{mapplanmodifier.RequiresReplaceIfConfigured()}},
			"source_control_provider":         schema.StringAttribute{MarkdownDescription: "Source control provider, such as github, gitlab, bitbucket, gitlab-custom or custom.", Computed: true, Optional: true},
			"repository":                      schema.StringAttribute{MarkdownDescription: "Repository slug or custom Git SSH URL. Never embed credentials.", Computed: true, Optional: true},
			"repository_url":                  schema.StringAttribute{MarkdownDescription: "Repository URL returned by Forge with URL credentials and query parameters removed.", Computed: true},
			"repository_status":               schema.StringAttribute{MarkdownDescription: "Status of the repository connection.", Computed: true},
			"branch":                          schema.StringAttribute{MarkdownDescription: "Repository branch. Sent as repository_branch on update.", Computed: true, Optional: true},
			"database":                        schema.StringAttribute{MarkdownDescription: "Database name returned by Forge.", Computed: true},
			"maintenance_mode":                schema.BoolAttribute{MarkdownDescription: "Whether maintenance mode is enabled.", Computed: true},
			"maintenance_status":              schema.StringAttribute{MarkdownDescription: "Pending maintenance mode transition.", Computed: true},
			"zero_downtime_deployments":       schema.BoolAttribute{MarkdownDescription: "Enable zero-downtime deployments. Changing this setting replaces the site.", Computed: true, Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured()}},
			"deployment_retention":            schema.Int64Attribute{MarkdownDescription: "Number of releases to retain for zero-downtime deployments, from 1 through 100.", Computed: true, Optional: true},
			"allow_wildcard_subdomains":       schema.BoolAttribute{MarkdownDescription: "Whether wildcard subdomains are allowed.", Computed: true, Optional: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplaceIfConfigured()}},
			"app_type":                        schema.StringAttribute{MarkdownDescription: "Detected application type.", Computed: true},
			"uses_envoyer":                    schema.BoolAttribute{MarkdownDescription: "Whether Envoyer manages deployments.", Computed: true},
			"created_at":                      schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":                      schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
			"tags":                            schema.SetAttribute{MarkdownDescription: "Site tag names. Forge accepts site tags only during creation.", Computed: true, Optional: true, ElementType: types.StringType, PlanModifiers: []planmodifier.Set{setplanmodifier.RequiresReplaceIfConfigured()}},
			"domain_mode":                     schema.StringAttribute{Optional: true, MarkdownDescription: "Domain mode, normally on-forge or custom. Used at creation."},
			"www_redirect_type":               schema.StringAttribute{Optional: true, MarkdownDescription: "Initial www redirection. Choose from-www, to-www or none."},
			"isolated_user":                   schema.StringAttribute{Optional: true, MarkdownDescription: "Initial isolated operating system user. The active user is exposed as user."},
			"nginx_template_id":               schema.Int64Attribute{Optional: true, MarkdownDescription: "Nginx template used at creation."},
			"source_control_provider_id":      schema.Int64Attribute{Optional: true, MarkdownDescription: "Connection ID when the organization has several accounts for the selected source control provider. Forge omits this ID from responses."},
			"database_id":                     schema.Int64Attribute{Optional: true, MarkdownDescription: "Database ID to attach during installation."},
			"database_user_id":                schema.Int64Attribute{Optional: true, MarkdownDescription: "Database user ID to attach during installation."},
			"statamic_setup":                  schema.StringAttribute{Optional: true, MarkdownDescription: "Statamic setup type used during installation."},
			"statamic_starter_kit":            schema.StringAttribute{Optional: true, MarkdownDescription: "Statamic starter kit for installation."},
			"statamic_super_user_email":       schema.StringAttribute{Optional: true, Sensitive: true, MarkdownDescription: "Initial Statamic superuser email address."},
			"statamic_super_user_password_wo": schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, MarkdownDescription: "Initial Statamic superuser password. Write-only, requires Terraform or OpenTofu 1.11 or later and a matching version."},
			"statamic_super_user_password_wo_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Positive revision of the write-only password. Changing a recorded revision replaces the site."},
			"install_composer_dependencies":           schema.BoolAttribute{Optional: true, MarkdownDescription: "Install Composer dependencies during provisioning."},
			"generate_deploy_key":                     schema.BoolAttribute{Optional: true, MarkdownDescription: "Use a supplied key pair for the initial clone. Set to true with `public_deploy_key` and `private_deploy_key_wo`. Register the public key with the repository host before creating the site."},
			"public_deploy_key":                       schema.StringAttribute{Optional: true, MarkdownDescription: "Public half of a custom deployment key pair for site creation."},
			"private_deploy_key_wo":                   schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, MarkdownDescription: "Private half of a custom deploy key pair. Write-only, requires Terraform or OpenTofu 1.11 or later and a matching version."},
			"private_deploy_key_wo_version":           schema.Int64Attribute{Optional: true, MarkdownDescription: "Positive revision of the write-only deploy key. Changing a recorded revision replaces the site."},
			"frontend_package_manager":                schema.StringAttribute{Optional: true, MarkdownDescription: "Frontend package manager for installation."},
			"frontend_build_command":                  schema.StringAttribute{Optional: true, MarkdownDescription: "Command used to build the frontend. Keep secrets in the application environment."},
			"nuxt_next_mode":                          schema.StringAttribute{Optional: true, MarkdownDescription: "Rendering mode of the Nuxt or Next application."},
			"nuxt_next_port":                          schema.Int64Attribute{Optional: true, MarkdownDescription: "Application port for Nuxt or Next."},
		},
	}
}

func (r *siteResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected resource client", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (r *siteResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config siteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.validate(&resp.Diagnostics, true)
	if resp.Diagnostics.HasError() {
		return
	}
	body, err := config.createBody()
	config.clearSecrets()
	if err != nil {
		resp.Diagnostics.AddError("Invalid site configuration", err.Error())
		return
	}
	idStr, err := r.client.Write(ctx, http.MethodPost, serverPath(config.Organization, config.ServerID)+"/sites", body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge site", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Forge accepted the site without a valid ID", "Inspect the site in Forge and import it before retrying.")
		return
	}
	state := config
	state.ID = types.Int64Value(id)
	err = r.waitForSite(ctx, &state, true, nil)
	if retainAcceptedCreate(ctx, req, resp, state.ID, state.Status, err, "A configured deployment_retention still needs to be checked and applied after the site is ready.") {
		return
	}
	if err == nil && configured(config.DeploymentRetention) && !config.DeploymentRetention.Equal(state.DeploymentRetention) {
		// Retention belongs only to UpdateSiteRequest.
		err = r.updateSite(ctx, &state, map[string]attr.Value{"deployment_retention": config.DeploymentRetention})
		if retainInterruptedConfirmation(ctx, req, resp, state.ID, state.Status, err, pendingAction, "Check deployment_retention after the next refresh.") {
			return
		}
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
	if err != nil {
		resp.Diagnostics.AddError("Unable to finish provisioning Forge site", err.Error())
	}
}

func (r *siteResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "", state.Status, err, state.RepositoryStatus) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge site", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteResource) readInto(ctx context.Context, m *siteResourceModel) error {
	a, item, _, err := readSite(ctx, r.client, m.Organization, m.ServerID, m.ID, true)
	if err != nil {
		return err
	}
	return m.set(ctx, item, a)
}

func siteReady(status string) (bool, error) {
	switch status {
	case "pending", "creating", "installing", "uninstalling":
		return false, nil
	case "failed", "error", "removing":
		return false, fmt.Errorf("site provisioning failed in Forge")
	default:
		return true, nil
	}
}

func (r *siteResource) waitForSite(ctx context.Context, m *siteResourceModel, creating bool, expected map[string]attr.Value) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		err := r.readInto(ctx, m)
		if creating && client.NotFound(err) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		if ready, err := siteReady(m.Status.ValueString()); err != nil || !ready {
			return false, err
		}
		if m.RepositoryStatus.ValueString() == "installing" {
			return false, nil
		}
		actual := m.updateFields()
		for name, value := range expected {
			if !value.Equal(actual[name]) {
				return false, nil
			}
		}
		return true, nil
	})
}

func (r *siteResource) updateSite(ctx context.Context, state *siteResourceModel, desired map[string]attr.Value) error {
	body, err := changedFields(desired, state.updateFields())
	if err != nil || len(body) == 0 {
		return err
	}
	if err := r.client.UpdateAsync(ctx, siteWritePath(state.Organization, state.ServerID, state.ID), body, "sites", state.ID.ValueInt64()); err != nil {
		return err
	}
	expected := make(map[string]attr.Value, len(body))
	for name := range body {
		expected[name] = desired[name]
	}
	// The API sometimes reports null for these values. Carry the explicitly
	// accepted write when the response cannot confirm them.
	if v, ok := expected["php_version"].(types.String); ok {
		state.PHPVersion = v
	}
	if v, ok := expected["type"].(types.String); ok {
		state.Type = v
	}
	return r.waitForSite(ctx, state, false, expected)
}

func (m siteResourceModel) updateSnapshot() map[string]attr.Value {
	fields := m.updateFields()
	maps.Copy(fields, m.replaceFields())
	fields["source_control_provider"] = m.SourceControlProvider
	fields["source_control_provider_id"] = m.SourceControlProviderID
	fields["repository"] = m.Repository
	return fields
}

// Check both endpoints' inputs before the first PUT and again after a Git
// switch. An intervening change is safe only if it already matches the plan.
func (r *siteResource) readForUpdate(ctx context.Context, current *siteResourceModel, prior, plan siteResourceModel) error {
	if err := r.readInto(ctx, current); err != nil {
		return err
	}
	if current.Name.ValueString() == "" || current.Status.ValueString() == "" {
		return fmt.Errorf("the site response is incomplete. Check Forge and review a new plan")
	}
	for _, status := range []types.String{current.Status, current.RepositoryStatus} {
		if ready, err := serverItemReady(status.ValueString()); err != nil || !ready {
			return fmt.Errorf("the site or repository is not ready for updates. Check Forge and review a new plan")
		}
	}
	// A branch-only update must still target the same repository.
	if configured(plan.Branch) && !plan.Branch.Equal(prior.Branch) {
		if !configured(plan.Repository) {
			plan.Repository = prior.Repository
		}
		if !configured(plan.SourceControlProvider) {
			plan.SourceControlProvider = prior.SourceControlProvider
		}
		if !configured(current.Repository) {
			return fmt.Errorf("cannot verify the repository for this branch change. Check Forge and review a new plan")
		}
	}
	before, actual := prior.updateSnapshot(), current.updateSnapshot()
	for name, wanted := range plan.updateSnapshot() {
		if configured(wanted) && !actual[name].Equal(before[name]) && !actual[name].Equal(wanted) {
			return fmt.Errorf("site setting %s changed after planning. Refresh and review a new plan", name)
		}
	}
	return nil
}

func (r *siteResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var config, plan, prior siteResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	validateSiteItemScope(&resp.Diagnostics, prior.Organization, prior.ServerID, prior.ID)
	if resp.Diagnostics.HasError() {
		return
	}
	if !configured(prior.ID) || !plan.Organization.Equal(prior.Organization) || !plan.ServerID.Equal(prior.ServerID) ||
		!plan.ID.IsNull() && !plan.ID.Equal(prior.ID) || !configured(plan.Type) {
		resp.Diagnostics.AddError("Invalid site update", "Refresh and review the site identity and type before updating.")
		return
	}
	inputs, before := config.updateSnapshot(), prior.updateSnapshot()
	for name, value := range plan.updateSnapshot() {
		if !value.IsUnknown() {
			continue
		}
		// An ignored optional+computed field with no previous value is
		// unknown at apply even when raw configuration supplies a value.
		if name != "source_control_provider_id" && (inputs[name].IsNull() || before[name].IsNull() && configured(inputs[name])) {
			continue
		}
		resp.Diagnostics.AddError("Incomplete site update", "Resolve "+name+" before updating the site.")
		return
	}
	for name, value := range plan.creationBaseline() {
		if value.IsUnknown() {
			resp.Diagnostics.AddError("Incomplete creation setting", "Resolve "+name+" before recording it in state.")
			return
		}
	}
	// Neither update endpoint accepts creation secrets. Preserve only
	// the planned baseline, including revisions.
	plan.validateSettings(&resp.Diagnostics, false)
	plan.clearSecrets()
	if resp.Diagnostics.HasError() {
		return
	}
	// Freeze the site delta before Git can change the observed settings.
	desired := plan.updateFields()
	for name, value := range desired {
		if inputs[name].IsNull() || !configured(value) || value.Equal(before[name]) {
			delete(desired, name)
		}
	}
	// A computed value alone cannot request a Git switch. A real switch
	// still needs the complete planned connection, including its branch.
	managed := plan
	if config.Repository.IsNull() {
		managed.Repository = types.StringNull()
	}
	if config.SourceControlProvider.IsNull() {
		managed.SourceControlProvider = types.StringNull()
	}
	changeGit := managed.gitChanged(prior)
	git := plan.gitConnection(prior.ID)
	if changeGit {
		git.validate(&resp.Diagnostics)
		if !configured(prior.Repository) || !configured(git.SourceControlProvider) || !configured(git.Repository) || !configured(git.Branch) {
			resp.Diagnostics.AddError("Incomplete Git change", "Verify the existing repository and plan a complete Git connection before updating.")
		}
		if resp.Diagnostics.HasError() {
			return
		}
	}
	state := prior
	if changeGit || len(desired) != 0 {
		if err := r.readForUpdate(ctx, &state, prior, plan); err != nil {
			resp.Diagnostics.AddError("Unable to verify Forge site before update", err.Error())
			return
		}
	}
	if changeGit && plan.gitChanged(state) {
		if err := git.put(ctx, r.client, false); err != nil {
			resp.Diagnostics.AddError("Unable to change Forge site repository", err.Error())
			return
		}
		// Once Git has confirmed its write, even the old connection is a
		// conflict. Do not follow it with a site or branch update.
		confirmed := prior
		confirmed.Repository, confirmed.SourceControlProvider, confirmed.Branch = git.Repository, git.SourceControlProvider, git.Branch
		if err := r.readForUpdate(ctx, &state, confirmed, plan); err != nil {
			resp.Diagnostics.AddError("Unable to read Forge site after Git change", err.Error())
			return
		}
	}
	state.siteProvisioning = plan.siteProvisioning
	if err := r.updateSite(ctx, &state, desired); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge site", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWaitAt(ctx, siteWritePath(state.Organization, state.ServerID, state.ID), siteReadPath(state.Organization, state.ID)); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge site", err.Error())
	}
}

func (r *siteResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "id")
}
