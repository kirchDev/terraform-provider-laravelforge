package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

var (
	_ resource.Resource                   = (*siteDomainResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteDomainResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteDomainResource)(nil)
	_ resource.ResourceWithImportState    = (*siteDomainResource)(nil)
)

// NewSiteDomainResource returns a new laravelforge_site_domain resource.
func NewSiteDomainResource() resource.Resource {
	return &siteDomainResource{}
}

type siteDomainResource struct {
	client *client.Client
}

// siteDomainAttributes mirrors the JSON:API "attributes" of a domain record.
type siteDomainAttributes struct {
	Name                    string `json:"name"`
	Type                    string `json:"type"`
	Status                  string `json:"status"`
	WwwRedirectType         string `json:"www_redirect_type"`
	AllowWildcardSubdomains bool   `json:"allow_wildcard_subdomains"`
	CreatedAt               string `json:"created_at"`
	UpdatedAt               string `json:"updated_at"`
}

type siteDomainResourceModel struct {
	Organization            types.String `tfsdk:"organization"`
	ServerID                types.Int64  `tfsdk:"server_id"`
	SiteID                  types.Int64  `tfsdk:"site_id"`
	ID                      types.Int64  `tfsdk:"id"`
	Name                    types.String `tfsdk:"name"`
	Type                    types.String `tfsdk:"type"`
	Status                  types.String `tfsdk:"status"`
	Enabled                 types.Bool   `tfsdk:"enabled"`
	Primary                 types.Bool   `tfsdk:"primary"`
	UpdateWordPressURLs     types.Bool   `tfsdk:"update_wordpress_urls"`
	WwwRedirectType         types.String `tfsdk:"www_redirect_type"`
	AllowWildcardSubdomains types.Bool   `tfsdk:"allow_wildcard_subdomains"`
	CreatedAt               types.String `tfsdk:"created_at"`
	UpdatedAt               types.String `tfsdk:"updated_at"`
}

func (r *siteDomainResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_domain"
}

func (r *siteDomainResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages a domain on a Laravel Forge site. Import with `organization/server_id/site_id/domain_id`. Changing the primary domain can rename the site directory on the server.",
		Attributes: map[string]schema.Attribute{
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
				MarkdownDescription: "ID of the site the domain belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the domain record.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "The name of the domain (e.g. `laravel.com`). Create-only.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"www_redirect_type": schema.StringAttribute{
				MarkdownDescription: "Type of `www` redirection (`from-www`, `to-www`, or `none`).",
				Required:            true,
			},
			"allow_wildcard_subdomains": schema.BoolAttribute{
				MarkdownDescription: "Whether the domain allows wildcard subdomains.",
				Optional:            true,
				Computed:            true,
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
			},
			"enabled": schema.BoolAttribute{
				MarkdownDescription: "Enable or disable the domain in place. Omit to leave activation unmanaged.",
				Optional:            true,
			},
			"primary": schema.BoolAttribute{
				MarkdownDescription: "Set to true to make this the primary domain. Only one domain per site can be primary. Omit this argument and promote a different domain to switch the primary.",
				Optional:            true,
			},
			"update_wordpress_urls": schema.BoolAttribute{
				MarkdownDescription: "When making this domain primary on a WordPress site, update WP_HOME and WP_SITEURL. Sent only when a promotion occurs.",
				Optional:            true,
			},
			"type":       schema.StringAttribute{MarkdownDescription: "The type of domain (`primary` or `alias`).", Computed: true},
			"status":     schema.StringAttribute{MarkdownDescription: "The status of the domain.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last-updated timestamp.", Computed: true},
		},
	}
}

func (r *siteDomainResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg siteDomainResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID)
	if resp.Diagnostics.HasError() {
		return
	}
	if !cfg.WwwRedirectType.IsUnknown() {
		switch cfg.WwwRedirectType.ValueString() {
		case "from-www", "to-www", "none":
		default:
			resp.Diagnostics.AddAttributeError(path.Root("www_redirect_type"), "Invalid www redirect type", "Use from-www, to-www or none.")
		}
	}
	if !cfg.Primary.IsUnknown() && !cfg.Primary.ValueBool() {
		if !cfg.Primary.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("primary"), "Cannot demote a domain directly", "Omit primary and set primary = true on the new primary domain.")
		}
		if !cfg.UpdateWordPressURLs.IsNull() {
			resp.Diagnostics.AddAttributeError(path.Root("update_wordpress_urls"), "Missing primary domain selection", "Set primary = true to request a WordPress URL update on promotion.")
		}
	}
}

func (r *siteDomainResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteDomainResource) basePath(m *siteDomainResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/domains"
}

func (r *siteDomainResource) itemPath(m *siteDomainResourceModel) string {
	return fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
}

func (r *siteDomainResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan siteDomainResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	body := map[string]any{
		"name":              plan.Name.ValueString(),
		"www_redirect_type": plan.WwwRedirectType.ValueString(),
	}
	if !plan.AllowWildcardSubdomains.IsNull() && !plan.AllowWildcardSubdomains.IsUnknown() {
		body["allow_wildcard_subdomains"] = plan.AllowWildcardSubdomains.ValueBool()
	} else {
		body["allow_wildcard_subdomains"] = false
	}

	idStr, err := r.client.Write(ctx, "POST", r.basePath(&plan), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge site domain", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id < 1 {
		resp.Diagnostics.AddError("Unexpected domain ID", "Forge did not return a positive domain ID.")
		return
	}
	plan.ID = types.Int64Value(id)

	actual := plan
	err = r.waitForDomain(ctx, &plan, &actual, true, "")
	if retainAcceptedCreate(ctx, req, resp, plan.ID, actual.Status, err, "Domain activation and primary-domain actions have not run. Apply again once the domain is ready.") {
		return
	}
	if err == nil {
		err = r.reconcile(ctx, &plan, &actual)
		if retainInterruptedConfirmation(ctx, req, resp, plan.ID, actual.Status, err, pendingAction, "Check domain activation and the primary domain before applying any remaining action.") {
			return
		}
	}
	if err != nil {
		// Keep the new identity even if a subsequent domain action fails.
		plan.Type, plan.Status, plan.CreatedAt, plan.UpdatedAt = types.StringNull(), types.StringNull(), types.StringNull(), types.StringNull()
		if plan.AllowWildcardSubdomains.IsUnknown() {
			plan.AllowWildcardSubdomains = types.BoolValue(false)
		}
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		resp.Diagnostics.AddError("Unable to finish creating Forge site domain", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *siteDomainResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteDomainResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "" && state.WwwRedirectType.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge site domain", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteDomainResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan siteDomainResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var prior siteDomainResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Avoid an unrelated Nginx change when only activating or promoting.
	if !prior.WwwRedirectType.Equal(plan.WwwRedirectType) || !prior.AllowWildcardSubdomains.Equal(plan.AllowWildcardSubdomains) {
		body := map[string]any{"www_redirect_type": plan.WwwRedirectType.ValueString()}
		if !plan.AllowWildcardSubdomains.IsNull() && !plan.AllowWildcardSubdomains.IsUnknown() {
			body["allow_wildcard_subdomains"] = plan.AllowWildcardSubdomains.ValueBool()
		}
		if _, err := r.client.Write(ctx, "PATCH", r.itemPath(&plan), body, nil); err != nil {
			resp.Diagnostics.AddError("Unable to update Forge site domain", err.Error())
			return
		}
	}
	actual := plan
	err := r.waitForDomain(ctx, &plan, &actual, false, "")
	if err == nil {
		err = r.reconcile(ctx, &plan, &actual)
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to reconcile Forge site domain", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Keep the initial read separate from activation and directory renames.
// A failed action must never be treated as an interrupted creation poll.
func (r *siteDomainResource) waitForDomain(ctx context.Context, plan, actual *siteDomainResourceModel, created bool, action string) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		if err := r.readInto(ctx, actual); err != nil {
			if created && action == "" && client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		switch actual.Status.ValueString() {
		case "pending", "connecting", "updating", "disabling", "enabling", "securing":
			return false, nil
		case "removing", "failed", "error":
			return false, fmt.Errorf("domain failed or is being removed by Forge")
		}
		switch action {
		case "enable":
			return actual.Status.ValueString() == "enabled", nil
		case "disable":
			return actual.Status.ValueString() == "disabled", nil
		case "mark-as-primary":
			return actual.Type.ValueString() == "primary", nil
		default:
			return actual.WwwRedirectType.Equal(plan.WwwRedirectType) &&
				(plan.AllowWildcardSubdomains.IsUnknown() || plan.AllowWildcardSubdomains.IsNull() || plan.AllowWildcardSubdomains.Equal(actual.AllowWildcardSubdomains)), nil
		}
	})
}

// Serialize actions to avoid racing the PATCH and a directory rename.
func (r *siteDomainResource) reconcile(ctx context.Context, plan, actual *siteDomainResourceModel) error {
	run := func(action string) error {
		body := map[string]any{"action": action}
		if action == "mark-as-primary" && !plan.UpdateWordPressURLs.IsNull() {
			body["update_wordpress_urls"] = plan.UpdateWordPressURLs.ValueBool()
		}
		if _, err := r.client.Write(ctx, "POST", r.itemPath(plan)+"/actions", body, nil); err != nil {
			return err
		}
		return r.waitForDomain(ctx, plan, actual, false, action)
	}
	if plan.Enabled.ValueBool() && actual.Status.ValueString() != "enabled" {
		if err := run("enable"); err != nil {
			return err
		}
	}
	if plan.Primary.ValueBool() && actual.Type.ValueString() != "primary" {
		if err := run("mark-as-primary"); err != nil {
			return err
		}
	}
	if !plan.Enabled.IsNull() && !plan.Enabled.ValueBool() && actual.Status.ValueString() != "disabled" {
		if err := run("disable"); err != nil {
			return err
		}
	}
	*plan = *actual
	return nil
}

func (r *siteDomainResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state siteDomainResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}
	endpoint := r.itemPath(&state)
	if err := r.client.Delete(ctx, endpoint); err != nil {
		if !client.NotFound(err) {
			resp.Diagnostics.AddError("Unable to delete Forge site domain", err.Error())
		}
		return
	}
	// The documented success response is 204, but processing is asynchronous.
	// Do not race a replacement using the same domain name.
	if err := r.client.WaitUntilGone(ctx, endpoint); err != nil {
		resp.Diagnostics.AddError("Unable to confirm removal of the Forge site domain", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/domain_id".
func (r *siteDomainResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id", "id")
}

// readInto GETs the domain record identified by m and fills the computed fields.
func (r *siteDomainResource) readInto(ctx context.Context, m *siteDomainResourceModel) error {
	var a siteDomainAttributes
	if err := readNumericItem(ctx, r.client, r.itemPath(m), m.ID, &a, "domainRecords"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	if !m.Primary.IsNull() {
		m.Primary = types.BoolValue(a.Type == "primary")
	}
	if !m.Enabled.IsNull() && (a.Status == "enabled" || a.Status == "disabled") {
		m.Enabled = types.BoolValue(a.Status == "enabled")
	}
	m.Type = types.StringValue(a.Type)
	m.Status = types.StringValue(a.Status)
	m.WwwRedirectType = types.StringValue(a.WwwRedirectType)
	m.AllowWildcardSubdomains = types.BoolValue(a.AllowWildcardSubdomains)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}

// Validate the path before treating a 404 as a missing site resource.
// Imports already check all components, but pre-existing state might not.
func validateSiteItemScope(diags *diag.Diagnostics, org types.String, ids ...types.Int64) {
	if diags.HasError() {
		return
	}
	if !org.IsUnknown() && !validOrgSegment(org.ValueString()) {
		diags.AddAttributeError(path.Root("organization"), "Invalid Forge organization", "Specify a non-empty organization slug without slashes.")
	}
	for _, id := range ids {
		if !id.IsUnknown() && id.ValueInt64() <= 0 {
			diags.AddError("Invalid Forge resource scope", "Server, site and resource IDs in the request path must be positive integers.")
			return
		}
	}
}
