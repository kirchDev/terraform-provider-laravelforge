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

var (
	_ resource.Resource                   = (*siteNpmCredentialResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteNpmCredentialResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*siteNpmCredentialResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteNpmCredentialResource)(nil)
	_ resource.ResourceWithImportState    = (*siteNpmCredentialResource)(nil)
)

// NewSiteNpmCredentialResource returns a new laravelforge_site_npm_credential
// resource.
func NewSiteNpmCredentialResource() resource.Resource {
	return &siteNpmCredentialResource{}
}

type siteNpmCredentialResource struct {
	client *client.Client
}

// siteNpmCredentialAttributes mirrors the JSON:API "attributes" of an NPM
// credential, including optional package scopes.
type siteNpmCredentialAttributes struct {
	Registry string   `json:"registry"`
	Token    *string  `json:"token"`
	Scopes   []string `json:"scopes"`
}

type siteNpmCredentialResourceModel struct {
	Organization   types.String `tfsdk:"organization"`
	ServerID       types.Int64  `tfsdk:"server_id"`
	SiteID         types.Int64  `tfsdk:"site_id"`
	ID             types.String `tfsdk:"id"`
	Registry       types.String `tfsdk:"registry"`
	Token          types.String `tfsdk:"token"`
	TokenWO        types.String `tfsdk:"token_wo"`
	TokenWOVersion types.Int64  `tfsdk:"token_wo_version"`
	Scopes         types.Set    `tfsdk:"scopes"`
}

func (r *siteNpmCredentialResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_npm_credential"
}

func (r *siteNpmCredentialResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages NPM registry authentication credentials for a Laravel Forge site, keyed by registry. Import with `organization/server_id/site_id/registry`. Supply the token in configuration after importing.",
		Attributes: map[string]schema.Attribute{
			"id":     schema.StringAttribute{MarkdownDescription: "Opaque credential ID returned by Forge.", Computed: true},
			"scopes": schema.SetAttribute{MarkdownDescription: "Package scopes routed to this registry, for example `@myorg` or `@awesome.me`. Omit to keep existing scopes or use an empty set to clear them.", ElementType: types.StringType, Computed: true, Optional: true},
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server hosting the site.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the site the credential belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"registry": schema.StringAttribute{
				Validators:          credentialValidators(),
				MarkdownDescription: "Registry host. Forge strips the URL scheme and trailing slashes. Acts as the credential's identifier.",
				Required:            true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(
					func(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
						resp.RequiresReplace = normalizeNpmRegistry(req.StateValue.ValueString()) != normalizeNpmRegistry(req.PlanValue.ValueString())
					},
					"Changing the registry host or path replaces this credential.",
					"Changing the registry host or path replaces this credential.",
				)},
			},
			"token": schema.StringAttribute{
				MarkdownDescription: "Sensitive token retained in state for compatibility with older clients. Configure either `token` or `token_wo`.",
				Optional:            true, Sensitive: true,
			},
			"token_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only token for OpenTofu or Terraform 1.11 or later. Every in-place update sent to Forge writes the value supplied at apply, including scope updates. A saved plan cannot verify that value. Pair it with `token_wo_version`.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"token_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision of `token_wo`. Increment to authorize a rotation or a scope update, even when reusing the token. Do not ignore the revision. The first revision after import or switching from `token` writes the credential in place.",
				Optional:            true,
			},
		},
	}
}

func (r *siteNpmCredentialResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.Registry.IsUnknown() && normalizeNpmRegistry(cfg.Registry.ValueString()) == "" {
		resp.Diagnostics.AddAttributeError(path.Root("registry"), "Empty registry", "Specify the registry that identifies this credential.")
	}
	for _, element := range cfg.Scopes.Elements() {
		scope := element.(types.String)
		if !scope.IsUnknown() && !validNpmScope(scope) {
			resp.Diagnostics.AddAttributeError(path.Root("scopes"), "Invalid npm scope", "Each scope must start with @ and include a name.")
			break
		}
	}
	validateSiteCredential("token", cfg.Token, cfg.TokenWO, cfg.TokenWOVersion, req.ClientCapabilities.WriteOnlyAttributesAllowed, &resp.Diagnostics)
}

// Core can still turn the first plan into a forced replacement. Warn here
// and enforce the revision in Update only when a scope PUT is needed.
func (r *siteNpmCredentialResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var plan, prior siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() || r.itemPath(&plan) != r.itemPath(&prior) ||
		!configured(plan.Scopes) || plan.Scopes.Equal(prior.Scopes) ||
		plan.TokenWOVersion.IsNull() || prior.TokenWOVersion.IsNull() {
		return
	}
	if plan.TokenWOVersion.IsUnknown() || plan.TokenWOVersion.Equal(prior.TokenWOVersion) {
		resp.Diagnostics.AddAttributeWarning(path.Root("token_wo_version"), "npm scope updates require a new token revision", "If the scopes still need an in-place update, Forge requires a token. The update will stop unless token_wo_version changes in the plan. Increment it even when reusing the same token.")
	}
}

func (r *siteNpmCredentialResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteNpmCredentialResource) basePath(m *siteNpmCredentialResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/npm/credentials"
}

// Forge identifies registries by host and optional path, even when the
// configuration uses a full URL. Retain the original spelling in state.
func normalizeNpmRegistry(registry string) string {
	registry = strings.TrimSpace(registry)
	if scheme, rest, ok := strings.Cut(registry, "://"); ok && (strings.EqualFold(scheme, "https") || strings.EqualFold(scheme, "http")) {
		registry = rest
	}
	return strings.Trim(registry, "/")
}

func validNpmScope(scope types.String) bool {
	return !scope.IsNull() && !scope.IsUnknown() && strings.HasPrefix(scope.ValueString(), "@") && len(scope.ValueString()) > 1
}

func siteNpmCredentialPath(org types.String, serverID, siteID types.Int64, registry string) string {
	return siteWritePath(org, serverID, siteID) + "/npm/credentials/" + url.PathEscape(normalizeNpmRegistry(registry))
}

func (r *siteNpmCredentialResource) itemPath(m *siteNpmCredentialResourceModel) string {
	return siteNpmCredentialPath(m.Organization, m.ServerID, m.SiteID, m.Registry.ValueString())
}

func (r *siteNpmCredentialResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	value := siteCredentialValue(ctx, req.Config, "token", plan.Token, plan.TokenWOVersion, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, "POST", &plan, value); err != nil {
		resp.Diagnostics.AddError("Unable to create Forge npm credential", err.Error())
		return
	}
	// The registry or repository is already a usable identity if
	// Forge accepted the write but a later read fails.
	plan.ID = types.StringNull()
	if plan.Scopes.IsUnknown() {
		plan.Scopes = types.SetNull(types.StringType)
	}
	if err := r.confirm(ctx, &plan, true); err != nil {
		resp.Diagnostics.AddError("Unable to confirm creation of Forge npm credential", err.Error())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteNpmCredentialResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if normalizeNpmRegistry(state.Registry.ValueString()) == "" {
		resp.Diagnostics.AddError("Invalid npm credential identity", "A registry is required to identify the credential.")
	}
	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.readInto(ctx, &state, false); err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge NPM credential", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteNpmCredentialResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}

	value := siteCredentialValue(ctx, req.Config, "token", plan.Token, plan.TokenWOVersion, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	// Every PUT needs a token. The write-only value is available only in
	// configuration, so its revision must agree with the plan that authorized it.
	if !plan.TokenWOVersion.IsNull() {
		var config siteNpmCredentialResourceModel
		resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
		if resp.Diagnostics.HasError() {
			return
		}
		if !config.TokenWOVersion.Equal(plan.TokenWOVersion) || prior.TokenWOVersion.IsUnknown() || r.itemPath(&config) != r.itemPath(&plan) {
			resp.Diagnostics.AddAttributeError(path.Root("token_wo_version"), "Conflicting npm token settings", "The write-only token must match the planned registry, site and token_wo_version. Review a new plan before updating the credential.")
			return
		}
	}
	if r.itemPath(&plan) != r.itemPath(&prior) || configured(plan.ID) && !plan.ID.Equal(prior.ID) {
		resp.Diagnostics.AddError("Unexpected npm credential identity", "Review the organization, server, site and registry before updating this credential.")
		return
	}
	// A saved rotation plan may predate new scopes. Only an unplanned set
	// can follow that change. A known set must still match the approved plan.
	current := prior
	if err := r.readInto(ctx, &current, true); err != nil {
		resp.Diagnostics.AddError("Unable to verify Forge npm credential before update", err.Error())
		return
	}
	// ID is normally unknown in the plan. Confirm the same credential
	// after PUT before recording a new revision.
	plan.ID = current.ID
	if !configured(plan.Scopes) {
		plan.Scopes = current.Scopes
	} else if !current.Scopes.Equal(prior.Scopes) && !current.Scopes.Equal(plan.Scopes) {
		resp.Diagnostics.AddError("npm scopes changed after planning", "Refresh and review a new plan before updating this credential. No token or scopes were written.")
		return
	}
	rotate := !plan.Token.Equal(prior.Token)
	if !plan.TokenWOVersion.IsNull() {
		rotate = !plan.TokenWOVersion.Equal(prior.TokenWOVersion)
	}
	if !rotate {
		if plan.Scopes.Equal(current.Scopes) {
			resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
			return
		}
		if !plan.TokenWOVersion.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("token_wo_version"), "npm token revision required", "Forge requires a token for every scope update. Increment token_wo_version and review a new plan before applying.")
			return
		}
	}
	if err := r.write(ctx, "PUT", &plan, value); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge npm credential", err.Error())
		return
	}
	if err := r.confirm(ctx, &plan, false); err != nil {
		resp.Diagnostics.AddError("Unable to confirm update of Forge npm credential", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteNpmCredentialResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteNpmCredentialResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID)
	if normalizeNpmRegistry(state.Registry.ValueString()) == "" {
		resp.Diagnostics.AddError("Invalid npm credential identity", "A registry is required to identify the credential.")
	}
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, r.itemPath(&state)); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge NPM credential", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/registry".
func (r *siteNpmCredentialResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 4)
	if len(parts) != 4 || !validOrgSegment(parts[0]) || !validCredentialSegment(parts[3]) {
		resp.Diagnostics.AddError("Invalid import ID", "Expected \"organization/server_id/site_id/registry\".")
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
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("registry"), parts[3])...)
}

func (r *siteNpmCredentialResource) write(ctx context.Context, method string, m *siteNpmCredentialResourceModel, secret string) error {
	body := map[string]any{"registry": normalizeNpmRegistry(m.Registry.ValueString()), "token": secret}
	if !m.Scopes.IsNull() && !m.Scopes.IsUnknown() {
		scopes := make([]string, 0, len(m.Scopes.Elements()))
		for _, raw := range m.Scopes.Elements() {
			scope := raw.(types.String)
			if !validNpmScope(scope) {
				return fmt.Errorf("each npm scope must begin with @ and include a package scope name")
			}
			scopes = append(scopes, scope.ValueString())
		}
		body["scopes"] = scopes
	}
	target := r.basePath(m)
	if method == "PUT" {
		target = r.itemPath(m)
	}
	_, err := r.client.Write(ctx, method, target, body, nil)
	return err
}

func (r *siteNpmCredentialResource) confirm(ctx context.Context, m *siteNpmCredentialResourceModel, created bool) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		actual := *m
		if err := r.readInto(ctx, &actual, !created); err != nil {
			if created && client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		if !m.Scopes.IsNull() && !m.Scopes.IsUnknown() && !m.Scopes.Equal(actual.Scopes) {
			return false, nil
		}
		*m = actual
		return true, nil
	})
}

// Forge may suppress or mask the secret on read. Preserve the configured
// value and leave it unset on import, even if an unmasked value is returned.
func (r *siteNpmCredentialResource) readInto(ctx context.Context, m *siteNpmCredentialResourceModel, updating bool) error {
	var a siteNpmCredentialAttributes
	id, err := r.client.Get(ctx, r.itemPath(m), &a)
	if err != nil {
		return err
	}
	if a.Registry != "" && normalizeNpmRegistry(a.Registry) != normalizeNpmRegistry(m.Registry.ValueString()) {
		return fmt.Errorf("unexpected registry in Forge credential response")
	}
	// A sparse response cannot authorize a replacement or prove that a
	// requested clear succeeded. Keep the existing import and create rules.
	if updating {
		if id == "" || configured(m.ID) && id != m.ID.ValueString() || a.Registry == "" || a.Scopes == nil {
			return fmt.Errorf("incomplete or conflicting npm credential response. Refresh and verify the registry and scopes in Forge")
		}
		seen := make(map[string]bool, len(a.Scopes))
		for _, scope := range a.Scopes {
			if seen[scope] || !validNpmScope(types.StringValue(scope)) {
				return fmt.Errorf("invalid or duplicate npm scopes returned by Forge")
			}
			seen[scope] = true
		}
	}
	m.ID = types.StringValue(id)
	if a.Scopes == nil {
		a.Scopes = []string{}
	}
	scopes, diags := types.SetValueFrom(ctx, types.StringType, a.Scopes)
	if diags.HasError() {
		return fmt.Errorf("invalid npm package scopes returned by Forge")
	}
	m.Scopes = scopes
	return nil
}
