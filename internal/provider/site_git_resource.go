package provider

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.ResourceWithConfigure      = (*siteGitResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteGitResource)(nil)
	_ resource.ResourceWithImportState    = (*siteGitResource)(nil)
)

// NewSiteGitResource manages the connection of a site with an existing repository.
func NewSiteGitResource() resource.Resource { return &siteGitResource{} }

type siteGitResource struct{ client *client.Client }

type siteGitModel struct {
	Organization                  types.String `tfsdk:"organization"`
	ServerID                      types.Int64  `tfsdk:"server_id"`
	SiteID                        types.Int64  `tfsdk:"site_id"`
	SourceControlProvider         types.String `tfsdk:"source_control_provider"`
	SourceControlProviderID       types.Int64  `tfsdk:"source_control_provider_id"`
	Repository                    types.String `tfsdk:"repository"`
	Branch                        types.String `tfsdk:"branch"`
	Status                        types.String `tfsdk:"status"`
	PerAccountPublicKey           types.String `tfsdk:"per_account_public_key"`
	PerAccountPrivateKeyWO        types.String `tfsdk:"per_account_private_key_wo"`
	PerAccountPrivateKeyWOVersion types.Int64  `tfsdk:"per_account_private_key_wo_version"`
}

func (r *siteGitResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_git"
}

func (r *siteGitResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Changes the repository of a site already connected to Git. Manage the connection here or on the site itself. Destroy stops managing Git and leaves the repository attached because Forge exposes no disconnect operation. Import with organization/server_id/site_id. A connection ID and key revision cannot be read back.",
		Attributes: map[string]schema.Attribute{
			"organization":                       schema.StringAttribute{Validators: segmentValidators(), Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "Organization slug."},
			"server_id":                          schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "Server ID."},
			"site_id":                            schema.Int64Attribute{Validators: positiveIDValidators(), Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}, MarkdownDescription: "Site ID."},
			"source_control_provider":            schema.StringAttribute{Required: true, MarkdownDescription: "One of github, gitlab, bitbucket, gitlab-custom or custom."},
			"source_control_provider_id":         schema.Int64Attribute{Optional: true, MarkdownDescription: "Connection ID. Required for multiple accounts on the same provider. Omit for custom Git."},
			"repository":                         schema.StringAttribute{Required: true, MarkdownDescription: "Repository slug such as example/app, or the SSH URL for custom Git. Never embed credentials."},
			"branch":                             schema.StringAttribute{Required: true, MarkdownDescription: "Branch deployed by the site."},
			"status":                             schema.StringAttribute{Computed: true, MarkdownDescription: "Repository installation status."},
			"per_account_public_key":             schema.StringAttribute{Optional: true, MarkdownDescription: "Existing provider-verified public deploy key. Supply the matching write-only private key."},
			"per_account_private_key_wo":         schema.StringAttribute{Optional: true, WriteOnly: true, Sensitive: true, MarkdownDescription: "Matching private key. Requires Terraform or OpenTofu 1.11 or later. Supply it from an ephemeral variable."},
			"per_account_private_key_wo_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Positive private key revision. Increase it to send a new key."},
		},
	}
}

func (r *siteGitResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func checkSiteGit(d *diag.Diagnostics, provider, repository, branch types.String, required bool) {
	enumDiagnostic(d, "source_control_provider", provider, "github", "gitlab", "bitbucket", "gitlab-custom", "custom")
	for name, value := range map[string]types.String{"source_control_provider": provider, "repository": repository, "branch": branch} {
		if !value.IsUnknown() && (required || !value.IsNull()) && strings.TrimSpace(value.ValueString()) == "" {
			d.AddAttributeError(path.Root(name), "Missing Git setting", "Provide a nonempty "+name+" to change the Git connection.")
		}
	}
	if configured(repository) {
		raw := repository.ValueString()
		if !safeRepositoryURL(&raw).Equal(repository) || strings.ContainsAny(raw, "\r\n") {
			d.AddAttributeError(path.Root("repository"), "Invalid Git repository", "Use a repository slug or an SSH URL without embedded credentials or query parameters.")
		}
	}
}

func (m siteGitModel) validate(d *diag.Diagnostics) {
	checkSiteGit(d, m.SourceControlProvider, m.Repository, m.Branch, true)
	validateWriteOnlyPair(d, "per_account_private_key_wo", m.PerAccountPrivateKeyWO, m.PerAccountPrivateKeyWOVersion)
	if !m.PerAccountPublicKey.IsUnknown() && !m.PerAccountPrivateKeyWO.IsUnknown() && (m.PerAccountPublicKey.IsNull() != m.PerAccountPrivateKeyWO.IsNull() || configured(m.PerAccountPublicKey) && strings.TrimSpace(m.PerAccountPublicKey.ValueString()) == "") {
		d.AddAttributeError(path.Root("per_account_public_key"), "Incomplete deployment key", "Set per_account_public_key and per_account_private_key_wo together.")
	}
}

func (r *siteGitResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config siteGitModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		config.validate(&resp.Diagnostics)
	}
}

func (m siteResourceModel) gitChanged(prior siteResourceModel) bool {
	return configured(m.SourceControlProvider) && !m.SourceControlProvider.Equal(prior.SourceControlProvider) ||
		configured(m.SourceControlProviderID) && !m.SourceControlProviderID.Equal(prior.SourceControlProviderID) ||
		configured(m.Repository) && !m.Repository.Equal(prior.Repository)
}

func (m siteResourceModel) gitConnection(id types.Int64) siteGitModel {
	return siteGitModel{Organization: m.Organization, ServerID: m.ServerID, SiteID: id, SourceControlProvider: m.SourceControlProvider, SourceControlProviderID: m.SourceControlProviderID, Repository: m.Repository, Branch: m.Branch}
}

func (m *siteGitModel) read(ctx context.Context, c *client.Client) error {
	a, _, _, err := readSite(ctx, c, m.Organization, m.ServerID, m.SiteID, false)
	if err != nil {
		return err
	}
	m.SourceControlProvider = types.StringPointerValue(a.Repository.Provider)
	m.Repository = repositoryName(m.SourceControlProvider, safeRepositoryURL(a.Repository.URL))
	m.Branch = types.StringPointerValue(a.Repository.Branch)
	m.Status = types.StringPointerValue(a.Repository.Status)
	return nil
}

func (m *siteGitModel) put(ctx context.Context, c *client.Client, sendKeys bool) error {
	fields := map[string]attr.Value{"source_control_provider": m.SourceControlProvider, "source_control_provider_id": m.SourceControlProviderID, "repository": m.Repository, "branch": m.Branch}
	if sendKeys {
		fields["per_account_public_key"] = m.PerAccountPublicKey
		fields["per_account_private_key"] = m.PerAccountPrivateKeyWO
	}
	body, err := requestFields(fields)
	if err != nil {
		return err
	}
	if _, err := c.Write(ctx, http.MethodPut, siteWritePath(m.Organization, m.ServerID, m.SiteID)+"/git", body, nil); err != nil {
		return err
	}
	return c.WaitFor(ctx, func() (bool, error) {
		current := *m
		if err := current.read(ctx, c); err != nil {
			return false, err
		}
		if current.Status.ValueString() == "installing" || current.Status.ValueString() == "removing" {
			return false, nil
		}
		if !current.SourceControlProvider.Equal(m.SourceControlProvider) || !current.Repository.Equal(repositoryName(m.SourceControlProvider, m.Repository)) || !current.Branch.Equal(m.Branch) {
			return false, nil
		}
		m.Status = current.Status
		return true, nil
	})
}

func (r *siteGitResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var config siteGitModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	config.validate(&resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	current := config
	if err := current.read(ctx, r.client); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge site before Git change", err.Error())
		return
	}
	if current.Repository.IsNull() {
		resp.Diagnostics.AddError("Site has no repository", "Forge requires a site with a repository before its Git connection can be changed.")
		return
	}
	if err := config.put(ctx, r.client, true); err != nil {
		resp.Diagnostics.AddError("Unable to configure site Git connection", err.Error())
		return
	}
	config.PerAccountPrivateKeyWO = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &config)...)
}

func (r *siteGitResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteGitModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := state.read(ctx, r.client); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read site Git connection", err.Error())
		return
	}
	if state.Repository.IsNull() {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteGitResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteGitModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if !plan.sameSite(prior) {
		resp.Diagnostics.AddError("Git site identity changed", "An in-place Git update must target the site in state.")
		return
	}
	// Forge accepts the two keys together. Removing both inputs only stops
	// managing them. An ignored revision or public key cannot authorize a PUT.
	keysChanged := !plan.PerAccountPrivateKeyWOVersion.Equal(prior.PerAccountPrivateKeyWOVersion) || !plan.PerAccountPublicKey.Equal(prior.PerAccountPublicKey)
	sendKeys := keysChanged && (!plan.PerAccountPublicKey.IsNull() || !plan.PerAccountPrivateKeyWOVersion.IsNull())
	if sendKeys {
		var config siteGitModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		if !plan.sameSite(config) || !configured(plan.PerAccountPublicKey) || !configured(plan.PerAccountPrivateKeyWOVersion) ||
			!plan.PerAccountPublicKey.Equal(config.PerAccountPublicKey) || !plan.PerAccountPrivateKeyWOVersion.Equal(config.PerAccountPrivateKeyWOVersion) ||
			!configured(config.PerAccountPrivateKeyWO) {
			resp.Diagnostics.AddAttributeError(path.Root("per_account_private_key_wo_version"), "Git key pair does not match the plan", "Supply the matching private key and plan the public key and revision together for the configured site.")
			return
		}
		plan.PerAccountPrivateKeyWO = config.PerAccountPrivateKeyWO
		plan.validate(&resp.Diagnostics)
	} else {
		checkSiteGit(&resp.Diagnostics, plan.SourceControlProvider, plan.Repository, plan.Branch, true)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	plan.Status = prior.Status
	if sendKeys || !plan.SourceControlProvider.Equal(prior.SourceControlProvider) || !plan.SourceControlProviderID.Equal(prior.SourceControlProviderID) || !plan.Repository.Equal(prior.Repository) || !plan.Branch.Equal(prior.Branch) {
		if err := plan.put(ctx, r.client, sendKeys); err != nil {
			resp.Diagnostics.AddError("Unable to change site Git connection", err.Error())
			return
		}
	}
	plan.PerAccountPrivateKeyWO = types.StringNull()
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (m siteGitModel) sameSite(other siteGitModel) bool {
	return m.Organization.Equal(other.Organization) && m.ServerID.Equal(other.ServerID) && m.SiteID.Equal(other.SiteID)
}

// There is no DELETE /git. Never detach or destroy the parent site.
func (r *siteGitResource) Delete(context.Context, resource.DeleteRequest, *resource.DeleteResponse) {}
func (r *siteGitResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
