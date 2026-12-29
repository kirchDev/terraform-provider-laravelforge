package provider

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"unicode/utf8"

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
	_ resource.ResourceWithValidateConfig = (*securityRuleResource)(nil)
	_ resource.Resource                   = (*securityRuleResource)(nil)
	_ resource.ResourceWithConfigure      = (*securityRuleResource)(nil)
	_ resource.ResourceWithImportState    = (*securityRuleResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*securityRuleResource)(nil)
)

// NewSecurityRuleResource returns a new laravelforge_security_rule resource.
func NewSecurityRuleResource() resource.Resource {
	return &securityRuleResource{}
}

type securityRuleResource struct {
	client *client.Client
}

type securityRuleResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	ID           types.Int64  `tfsdk:"id"`
	Name         types.String `tfsdk:"name"`
	Path         types.String `tfsdk:"path"`
	Credentials  types.List   `tfsdk:"credentials"`
	Status       types.String `tfsdk:"status"`
	CreatedAt    types.String `tfsdk:"created_at"`
	UpdatedAt    types.String `tfsdk:"updated_at"`
}

func (r *securityRuleResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_security_rule"
}

func (r *securityRuleResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages HTTP basic authentication on a Laravel Forge site. Supply the complete list of credentials when creating or editing a rule. Forge never returns the credentials. Import as `organization/server_id/site_id/id`. Existing rules can be read without managing credentials.",
		Attributes: map[string]schema.Attribute{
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
				MarkdownDescription: "Numeric ID of the site to attach the rule to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"id": schema.Int64Attribute{
				MarkdownDescription: "Numeric ID of the security rule.",
				Computed:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.UseStateForUnknown()},
			},
			"name": schema.StringAttribute{
				MarkdownDescription: "Security rule name.",
				Required:            true,
			},
			"path": schema.StringAttribute{
				MarkdownDescription: "Protected path. Omit at creation to protect all routes. Existing rules retain their path if omitted.",
				Optional:            true, Computed: true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"credentials": schema.ListNestedAttribute{
				MarkdownDescription: "At least one unique username is required on create and update. Each username needs a write-only password on creation. On update, supply a password for every new username. A known username alone retains its existing password. OpenTofu or Terraform 1.11 or later is required to send passwords.",
				Optional:            true,
				Sensitive:           true,
				NestedObject: schema.NestedAttributeObject{Attributes: map[string]schema.Attribute{
					"username":         schema.StringAttribute{Required: true, MarkdownDescription: "Username for this rule, up to 50 characters."},
					"password":         schema.StringAttribute{Optional: true, Sensitive: true, WriteOnly: true, MarkdownDescription: "Write-only password. Sent for new usernames and when `password_version` changes. Omitted from plan and state."},
					"password_version": schema.Int64Attribute{Optional: true, MarkdownDescription: "Positive password revision. Set or increment it to rotate the password of this username."},
				}},
			},
			"status":     schema.StringAttribute{MarkdownDescription: "Provisioning status.", Computed: true},
			"created_at": schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at": schema.StringAttribute{MarkdownDescription: "Last-update timestamp.", Computed: true},
		},
	}
}

type securityRuleCredential struct {
	Username        types.String `tfsdk:"username"`
	Password        types.String `tfsdk:"password"`
	PasswordVersion types.Int64  `tfsdk:"password_version"`
}

// An attribute diagnostic can make the CLI print the entire credentials
// expression, including inline passwords from other entries.
func securityRuleCredentialError(d *diag.Diagnostics, index int, summary, detail string) {
	d.AddError(summary, fmt.Sprintf("Check credentials[%d]. %s", index, detail))
}

func securityRuleCredentials(ctx context.Context, values types.List, creating bool, diags *diag.Diagnostics) []securityRuleCredential {
	var credentials []securityRuleCredential
	if values.IsUnknown() {
		return nil
	}
	if values.IsNull() || len(values.Elements()) == 0 {
		diags.AddError("Missing credentials", "Supply the full list of credentials when creating or editing a security rule.")
		return nil
	}
	for _, v := range values.Elements() {
		if v.IsUnknown() {
			return nil
		}
		if v.IsNull() {
			diags.AddError("Invalid credentials", "Credentials must contain a username.")
			return nil
		}
	}
	diags.Append(values.ElementsAs(ctx, &credentials, false)...)
	seen := map[string]bool{}
	for i, credential := range credentials {
		if !credential.Username.IsUnknown() {
			name := credential.Username.ValueString()
			if strings.TrimSpace(name) == "" || utf8.RuneCountInString(name) > 50 || seen[name] {
				securityRuleCredentialError(diags, i, "Invalid username", "Use a unique, nonempty username of up to 50 characters.")
			}
			seen[name] = true
		}
		pw, version := credential.Password, credential.PasswordVersion
		if creating && pw.IsNull() {
			securityRuleCredentialError(diags, i, "Missing credential password", "Each credential requires a password to create or replace a rule.")
		}
		if configured(version) && version.ValueInt64() <= 0 {
			securityRuleCredentialError(diags, i, "Invalid password revision", "Supply a password and a positive revision when setting password_version.")
		}
		if !pw.IsNull() && !pw.IsUnknown() && pw.ValueString() == "" {
			securityRuleCredentialError(diags, i, "Empty credential password", "Provide a nonempty password or omit it when retaining the existing password.")
		}
	}
	return credentials
}

func (r *securityRuleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config securityRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if configured(config.Name) && (strings.TrimSpace(config.Name.ValueString()) == "" || utf8.RuneCountInString(config.Name.ValueString()) > 255) {
		resp.Diagnostics.AddAttributeError(path.Root("name"), "Invalid security rule name", "Specify a nonempty name of up to 255 characters.")
	}
	if configured(config.Path) && utf8.RuneCountInString(config.Path.ValueString()) > 255 {
		resp.Diagnostics.AddAttributeError(path.Root("path"), "Invalid security rule path", "Specify a protected path of up to 255 characters.")
	}
	if !config.Credentials.IsNull() {
		// Validate the original input here. An ignored entry can retain a
		// revision but lose its write-only password during planning.
		for i, c := range securityRuleCredentials(ctx, config.Credentials, false, &resp.Diagnostics) {
			if !c.PasswordVersion.IsNull() && c.Password.IsNull() {
				securityRuleCredentialError(&resp.Diagnostics, i, "Invalid password revision", "Supply a password when setting password_version.")
			}
		}
	}
}

func (r *securityRuleResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var config securityRuleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	creating := req.State.Raw.IsNull()
	var previous securityRuleResourceModel
	if !creating {
		var plan securityRuleResourceModel
		resp.Diagnostics.Append(req.State.Get(ctx, &previous)...)
		resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
		if resp.Diagnostics.HasError() {
			return
		}
		creating = !plan.Organization.Equal(previous.Organization) || !plan.ServerID.Equal(previous.ServerID) || !plan.SiteID.Equal(previous.SiteID)
		// Old state and imported rules have no readable credential list.
		if !creating && config.Credentials.IsNull() && previous.Credentials.IsNull() && plan.Name.Equal(previous.Name) && (config.Path.IsNull() || plan.Path.Equal(previous.Path)) {
			return
		}
	}
	credentials := securityRuleCredentials(ctx, config.Credentials, creating, &resp.Diagnostics)
	if creating || resp.Diagnostics.HasError() {
		return
	}
	known := securityRuleCredentialsByName(ctx, previous.Credentials, &resp.Diagnostics)
	for i, c := range credentials {
		if !configured(c.Username) || !c.Password.IsNull() {
			continue
		}
		prior, exists := known[c.Username.ValueString()]
		if !exists && !previous.Credentials.IsNull() {
			missingNewCredentialPassword(i, &resp.Diagnostics)
		} else if configured(c.PasswordVersion) && (!exists || !c.PasswordVersion.Equal(prior.PasswordVersion)) {
			securityRuleCredentialError(&resp.Diagnostics, i, "Missing password for planned revision", "Supply the write-only password for the planned revision. Check ignored credential fields.")
		}
	}
}

func securityRuleCredentialsByName(ctx context.Context, values types.List, d *diag.Diagnostics) map[string]securityRuleCredential {
	if values.IsNull() {
		return nil
	}
	credentials := securityRuleCredentials(ctx, values, false, d)
	if len(credentials) == 0 && !d.HasError() {
		d.AddError("Unknown credentials", "Resolve the usernames and password revisions before applying.")
	}
	result := make(map[string]securityRuleCredential, len(credentials))
	for _, c := range credentials {
		if c.Username.IsUnknown() || c.PasswordVersion.IsUnknown() {
			d.AddError("Unknown credentials", "Resolve the usernames and password revisions before applying.")
			return nil
		}
		result[c.Username.ValueString()] = c
	}
	return result
}

func missingNewCredentialPassword(index int, d *diag.Diagnostics) {
	securityRuleCredentialError(d, index, "Missing password for new credential", "Supply a write-only password when adding or renaming a username.")
}

// The PUT requires the complete planned list. Only a new username or a
// changed revision can consume a password from the unfiltered configuration.
func plannedRuleCredentials(ctx context.Context, planned, config, previous types.List, d *diag.Diagnostics) []securityRuleCredential {
	credentials := securityRuleCredentials(ctx, planned, false, d)
	old := securityRuleCredentialsByName(ctx, previous, d)
	inputs := securityRuleCredentialsByName(ctx, config, d)
	if d.HasError() {
		return nil
	}
	for i := range credentials {
		c := &credentials[i]
		if c.Username.IsUnknown() || c.PasswordVersion.IsUnknown() {
			d.AddError("Unknown credentials", "Provide known credentials before applying a security rule.")
			return nil
		}
		name := c.Username.ValueString()
		prior, exists := old[name]
		if exists && (c.PasswordVersion.IsNull() || c.PasswordVersion.Equal(prior.PasswordVersion)) {
			c.Password = types.StringNull()
			continue
		}
		input, ok := inputs[name]
		if !ok || !input.PasswordVersion.Equal(c.PasswordVersion) || (!c.PasswordVersion.IsNull() && input.Password.IsNull()) {
			d.AddError("Cannot match planned credential", "Match each new username and password revision to its write-only input. Review ignored credential fields and create a new plan.")
			return nil
		}
		// An imported rule can adopt explicitly supplied names without a
		// password. A new name on a managed rule always needs one.
		if input.Password.IsNull() && !previous.IsNull() {
			missingNewCredentialPassword(i, d)
			return nil
		}
		c.Password = input.Password
	}
	return credentials
}

func securityRuleBody(ctx context.Context, plan *securityRuleResourceModel, configured types.List, previous *securityRuleResourceModel, diags *diag.Diagnostics) map[string]any {
	var credentials []securityRuleCredential
	if previous == nil {
		credentials = securityRuleCredentials(ctx, configured, true, diags)
	} else {
		if plan.Name.IsUnknown() || plan.Name.IsNull() || plan.Path.IsUnknown() {
			diags.AddError("Incomplete security rule plan", "Resolve the security rule name and protected path before applying.")
			return nil
		}
		credentials = plannedRuleCredentials(ctx, plan.Credentials, configured, previous.Credentials, diags)
	}
	if diags.HasError() {
		return nil
	}
	if len(credentials) == 0 {
		diags.AddError("Unknown credentials", "Provide known credentials before applying a security rule.")
		return nil
	}
	entries := make([]map[string]string, 0, len(credentials))
	for _, c := range credentials {
		if c.Username.IsUnknown() || c.Password.IsUnknown() || c.PasswordVersion.IsUnknown() {
			diags.AddError("Unknown credentials", "Provide known credentials before applying a security rule.")
			return nil
		}
		entry := map[string]string{"username": c.Username.ValueString()}
		if !c.Password.IsNull() {
			entry["password"] = c.Password.ValueString()
		}
		entries = append(entries, entry)
	}
	body := map[string]any{"name": plan.Name.ValueString(), "credentials": entries}
	if !plan.Path.IsNull() && !plan.Path.IsUnknown() {
		body["path"] = plan.Path.ValueString()
	} else if previous != nil && !previous.Path.IsNull() {
		body["path"] = nil
	}
	return body
}

func (r *securityRuleResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// Both reads and writes are scoped to the site on this server.
func (r *securityRuleResource) basePath(m *securityRuleResourceModel) string {
	return fmt.Sprintf("/api/orgs/%s/servers/%d/sites/%d/security-rules",
		url.PathEscape(m.Organization.ValueString()), m.ServerID.ValueInt64(), m.SiteID.ValueInt64())
}

func (r *securityRuleResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan securityRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var configured types.List
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credentials"), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := securityRuleBody(ctx, &plan, configured, nil, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	idStr, err := r.client.Write(ctx, "POST", r.basePath(&plan), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge security rule", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil || id <= 0 {
		resp.Diagnostics.AddError("Unexpected security rule ID", "Forge did not return a positive integer ID. Check Forge before retrying.")
		return
	}
	plan.ID = types.Int64Value(id)

	if err := r.waitForRule(ctx, &plan, body); err != nil {
		if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "") {
			return
		}
		preserveServerItem(ctx, resp, plan.Organization, plan.ServerID, plan.ID)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("site_id"), plan.SiteID)...)
		resp.Diagnostics.AddError("Unable to read security rule after create", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *securityRuleResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state securityRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	err := r.readInto(ctx, &state)
	if retainCheckedRead(ctx, req, resp, state.Name.ValueString() != "", state.Status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge security rule", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *securityRuleResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan securityRuleResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}

	var previous securityRuleResourceModel
	var configured types.List
	resp.Diagnostics.Append(req.State.Get(ctx, &previous)...)
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("credentials"), &configured)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body := securityRuleBody(ctx, &plan, configured, &previous, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}

	itemPath := fmt.Sprintf("%s/%d", r.basePath(&plan), plan.ID.ValueInt64())
	if _, err := r.client.Write(ctx, "PUT", itemPath, body, nil); err != nil {
		resp.Diagnostics.AddError("Unable to update Forge security rule", err.Error())
		return
	}
	if err := r.waitForRule(ctx, &plan, body); err != nil {
		resp.Diagnostics.AddError("Unable to read security rule after update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *securityRuleResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state securityRuleResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	itemPath := fmt.Sprintf("%s/%d", r.basePath(&state), state.ID.ValueInt64())
	if err := r.client.DeleteAndWait(ctx, itemPath); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge security rule", err.Error())
	}
}

// ImportState accepts "organization/server_id/site_id/id".
func (r *securityRuleResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id", "id")
}

// A queued update can briefly return the previous rule with status installed.
// Only confirm it when the readable values from the request have converged.
func (r *securityRuleResource) waitForRule(ctx context.Context, plan *securityRuleResourceModel, body map[string]any) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		actual := *plan
		if err := r.readInto(ctx, &actual); err != nil {
			if client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		if ready, err := serverItemReady(actual.Status.ValueString()); err != nil || !ready {
			return false, err
		}
		if !actual.Name.Equal(plan.Name) {
			return false, nil
		}
		if _, sent := body["path"]; sent && !actual.Path.Equal(plan.Path) {
			return false, nil
		}
		*plan = actual
		return true, nil
	})
}

// readInto GETs the security rule identified by m and fills computed/optional
// fields. The single-rule read is server+site-scoped (item route supports GET).
func (r *securityRuleResource) readInto(ctx context.Context, m *securityRuleResourceModel) error {
	itemPath := fmt.Sprintf("%s/%d", r.basePath(m), m.ID.ValueInt64())
	var a securityRuleAttributes
	if err := readNumericItem(ctx, r.client, itemPath, m.ID, &a, "securityRules"); err != nil {
		return err
	}
	m.Name = types.StringValue(a.Name)
	m.Path = types.StringPointerValue(a.Path)
	m.Status = types.StringPointerValue(a.Status)
	m.CreatedAt = types.StringValue(a.CreatedAt)
	m.UpdatedAt = types.StringValue(a.UpdatedAt)
	return nil
}
