package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- CRUD-resource pattern: a Composer auth credential on a Forge site, keyed
// by repository host. The id is the {repository} string (also the item-path
// key). Create=POST collection, Update=PUT item, Delete=DELETE item.
// repository is the identity (RequiresReplace); username/password are mutable.
// password is sensitive. ---

var (
	_ resource.Resource                   = (*siteComposerCredentialResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteComposerCredentialResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*siteComposerCredentialResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteComposerCredentialResource)(nil)
	_ resource.ResourceWithImportState    = (*siteComposerCredentialResource)(nil)
)

// NewSiteComposerCredentialResource returns a new laravelforge_site_composer_credential resource.
func NewSiteComposerCredentialResource() resource.Resource {
	return &siteComposerCredentialResource{}
}

type siteComposerCredentialResource struct {
	client *client.Client
}

// siteComposerCredentialAttributes mirrors the JSON:API "attributes" of a
// Composer credential (read shape).
type siteComposerCredentialAttributes struct {
	Repository string  `json:"repository"`
	Username   string  `json:"username"`
	Password   *string `json:"password"`
}

type siteComposerCredentialResourceModel struct {
	Organization      types.String `tfsdk:"organization"`
	ServerID          types.Int64  `tfsdk:"server_id"`
	SiteID            types.Int64  `tfsdk:"site_id"`
	ID                types.String `tfsdk:"id"`
	Repository        types.String `tfsdk:"repository"`
	Username          types.String `tfsdk:"username"`
	Password          types.String `tfsdk:"password"`
	PasswordWO        types.String `tfsdk:"password_wo"`
	PasswordWOVersion types.Int64  `tfsdk:"password_wo_version"`
}

func (r *siteComposerCredentialResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_composer_credential"
}

func (r *siteComposerCredentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a Composer authentication credential for a repository on a Laravel Forge site. Import with `organization/server_id/site_id/repository`. Supply the password in configuration after importing.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{MarkdownDescription: "Opaque credential ID returned by Forge.", Computed: true},
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the server the site belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "Numeric ID of the site the credential belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"repository": schema.StringAttribute{
				Validators:          credentialValidators(),
				MarkdownDescription: "Repository host the credential authenticates against (the credential's identity).",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"username": schema.StringAttribute{
				MarkdownDescription: "Username for the Composer credential.",
				Required:            true,
			},
			"password": schema.StringAttribute{
				MarkdownDescription: "Sensitive password retained in state for compatibility with older clients. Configure either `password` or `password_wo`.",
				Optional:            true, Sensitive: true,
			},
			"password_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only password. Requires OpenTofu or Terraform 1.11 or later and `password_wo_version`. Forge requires a password on every update. Supply the intended value at apply time, even with a saved plan. The provider cannot compare it with a previous value. Do not rely on `ignore_changes` for this argument.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"password_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision of `password_wo`. Increment it to rotate the password or change `username` in place, even when reusing the password. If a username update requires a write, apply stops unless the revision changes in the plan. Setting the first revision after import or switching from `password` writes the password once.",
				Optional:            true,
			},
		},
	}
}

func (r *siteComposerCredentialResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.Repository.IsUnknown() && strings.TrimSpace(cfg.Repository.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("repository"), "Empty repository", "Specify the repository that identifies this credential.")
	}
	validateSiteCredential("password", cfg.Password, cfg.PasswordWO, cfg.PasswordWOVersion, req.ClientCapabilities.WriteOnlyAttributesAllowed, &resp.Diagnostics)
}

func (r *siteComposerCredentialResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, prior siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || r.itemPath(&plan) != r.itemPath(&prior) || !plan.Password.IsNull() ||
		!configured(plan.Username) || plan.Username.Equal(prior.Username) {
		return
	}
	if plan.PasswordWOVersion.ValueInt64() > 0 && !plan.PasswordWOVersion.Equal(prior.PasswordWOVersion) {
		return
	}
	if plan.PasswordWOVersion.IsNull() {
		var revision types.Int64
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("password_wo_version"), &revision)...)
		if resp.Diagnostics.HasError() || revision.IsNull() {
			return
		}
	}
	// A forced replacement can still look like an update on the first pass.
	// Only Update knows whether an in-place write is actually needed.
	resp.Diagnostics.AddAttributeWarning(path.Root("password_wo_version"), "Composer username change may require a new password revision",
		"Forge requires a password for every update. If an in-place write is needed, apply will stop unless password_wo_version changes in the plan. Increment it even when reusing the same password.")
}

func (r *siteComposerCredentialResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got: %T.", req.ProviderData))
		return
	}
	r.client = c
}

// basePath is the site-scoped collection path; Create (POST) lives here.
func (r *siteComposerCredentialResource) basePath(m *siteComposerCredentialResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/composer/credentials"
}

func siteComposerCredentialPath(org types.String, serverID, siteID types.Int64, repository string) string {
	return siteWritePath(org, serverID, siteID) + "/composer/credentials/" + url.PathEscape(repository)
}

func (r *siteComposerCredentialResource) itemPath(m *siteComposerCredentialResourceModel) string {
	return siteComposerCredentialPath(m.Organization, m.ServerID, m.SiteID, m.Repository.ValueString())
}

func (r *siteComposerCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	value := siteCredentialValue(ctx, req.Config, "password", plan.Password, plan.PasswordWOVersion, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, "POST", &plan, value); err != nil {
		resp.Diagnostics.AddError("Unable to create Forge composer credential", err.Error())
		return
	}
	// The registry or repository is already a usable identity if
	// Forge accepted the write but a later read fails.
	plan.ID = types.StringNull()
	if err := r.confirm(ctx, &plan, true); err != nil {
		resp.Diagnostics.AddError("Unable to confirm creation of Forge Composer credential", err.Error())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteComposerCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if strings.TrimSpace(state.Repository.ValueString()) == "" {
		resp.Diagnostics.AddError("Invalid Composer credential identity", "A repository is required to identify the credential.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge composer credential", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteComposerCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.itemPath(&plan) != r.itemPath(&prior) {
		resp.Diagnostics.AddError("Composer credential identity changed", "An in-place update must target the credential in state.")
		return
	}
	if !configured(plan.Username) || strings.TrimSpace(plan.Username.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("username"), "Missing Composer username", "Provide a known, nonempty username before updating the credential.")
		return
	}
	sameRevision := plan.PasswordWOVersion.Equal(prior.PasswordWOVersion)
	if plan.Username.Equal(prior.Username) && plan.Password.Equal(prior.Password) && sameRevision {
		resp.State = req.State
		return
	}
	value := plan.Password
	if !plan.Password.IsNull() {
		validateSiteCredential("password", plan.Password, types.StringNull(), plan.PasswordWOVersion, false, &resp.Diagnostics)
	} else if sameRevision && plan.PasswordWOVersion.ValueInt64() > 0 {
		// The username may have converged since the saved plan. A GET
		// cannot confirm a write-only password rotation.
		current := prior
		if err := r.readInto(ctx, &current); err != nil {
			resp.Diagnostics.AddError("Unable to check Forge Composer username", err.Error())
			return
		}
		if current.Username.Equal(plan.Username) {
			resp.Diagnostics.Append(resp.State.Set(ctx, &current)...)
			return
		}
		resp.Diagnostics.AddAttributeError(path.Root("password_wo_version"), "Composer username update requires a password revision",
			"Forge requires a password for every update. Increment password_wo_version and ensure the change appears in the plan, even when reusing the same password.")
		return
	} else {
		var config siteComposerCredentialResourceModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		if plan.PasswordWOVersion.ValueInt64() < 1 || prior.PasswordWOVersion.IsUnknown() ||
			!config.PasswordWOVersion.Equal(plan.PasswordWOVersion) || r.itemPath(&config) != r.itemPath(&plan) {
			resp.Diagnostics.AddAttributeError(path.Root("password_wo_version"), "No matching Composer password in the plan",
				"Plan a password or a positive password_wo_version change for the configured credential. Remove any ignore_changes that suppresses the intended update.")
			return
		}
		value = config.PasswordWO
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if !configured(value) || value.ValueString() == "" {
		resp.Diagnostics.AddAttributeError(path.Root("password"), "Missing Composer password", "Provide a known, nonempty password or password_wo before updating the credential.")
		return
	}
	if err := r.write(ctx, "PUT", &plan, value.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge composer credential", err.Error())
		return
	}
	if err := r.confirm(ctx, &plan, false); err != nil {
		resp.Diagnostics.AddError("Unable to confirm update of Forge Composer credential", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteComposerCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteComposerCredentialResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if strings.TrimSpace(state.Repository.ValueString()) == "" {
		resp.Diagnostics.AddError("Invalid Composer credential identity", "A repository is required to identify the credential.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, r.itemPath(&state)); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge composer credential", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/repository".
func (r *siteComposerCredentialResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 4)
	if len(parts) != 4 || !validOrgSegment(parts[0]) || !validCredentialSegment(parts[3]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"organization/server_id/site_id/repository\".")
		return
	}
	serverID, err1 := orgNumericID(parts[1])
	siteID, err2 := orgNumericID(parts[2])
	if err1 != nil || err2 != nil {
		resp.Diagnostics.AddError("Invalid import ID", "server_id and site_id must be positive integers.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("organization"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("server_id"), serverID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site_id"), siteID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("repository"), parts[3])...)
}

func (r *siteComposerCredentialResource) write(ctx context.Context, method string, m *siteComposerCredentialResourceModel, secret string) error {
	body := map[string]any{"repository": m.Repository.ValueString(), "username": m.Username.ValueString(), "password": secret}
	target := r.basePath(m)
	if method == "PUT" {
		target = r.itemPath(m)
	}
	_, err := r.client.Write(ctx, method, target, body, nil)
	return err
}

func (r *siteComposerCredentialResource) confirm(ctx context.Context, m *siteComposerCredentialResourceModel, created bool) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		actual := *m
		if err := r.readInto(ctx, &actual); err != nil {
			if created && client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		if !m.Username.Equal(actual.Username) {
			return false, nil
		}
		*m = actual
		return true, nil
	})
}

// Forge may suppress or mask the secret on read. Preserve the configured
// value and leave it unset on import, even if an unmasked value is returned.
func (r *siteComposerCredentialResource) readInto(ctx context.Context, m *siteComposerCredentialResourceModel) error {
	var a siteComposerCredentialAttributes
	id, err := r.client.Get(ctx, r.itemPath(m), &a)
	if err != nil {
		return err
	}
	if a.Repository != "" && normalizeNpmRegistry(a.Repository) != normalizeNpmRegistry(m.Repository.ValueString()) {
		return fmt.Errorf("unexpected repository in Forge credential response")
	}
	m.ID = types.StringValue(id)
	m.Username = types.StringValue(a.Username)
	return nil
}
