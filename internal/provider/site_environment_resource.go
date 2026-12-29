package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

// --- Singleton-resource pattern: the site's .env file (one per site). No own
// id; identity is the parent ids (organization/server_id/site_id). Read=GET the
// environment path, Create==Update=PUT it, Delete is a no-op (the .env always
// exists for a site; we just stop managing it). Content is sensitive. ---

var (
	_ resource.Resource                   = (*siteEnvironmentResource)(nil)
	_ resource.ResourceWithValidateConfig = (*siteEnvironmentResource)(nil)
	_ resource.ResourceWithConfigure      = (*siteEnvironmentResource)(nil)
	_ resource.ResourceWithImportState    = (*siteEnvironmentResource)(nil)
)

// NewSiteEnvironmentResource returns a new laravelforge_site_environment resource.
func NewSiteEnvironmentResource() resource.Resource {
	return &siteEnvironmentResource{}
}

type siteEnvironmentResource struct {
	client *client.Client
}

// siteEnvironmentAttributes mirrors the JSON:API "attributes" of the
// environment resource (read shape): the rendered .env file contents.
type siteEnvironmentAttributes struct {
	Content *string `json:"content"`
}

type siteEnvironmentResourceModel struct {
	Organization           types.String `tfsdk:"organization"`
	ServerID               types.Int64  `tfsdk:"server_id"`
	SiteID                 types.Int64  `tfsdk:"site_id"`
	Environment            types.String `tfsdk:"environment"`
	Cache                  types.Bool   `tfsdk:"cache"`
	Queues                 types.Bool   `tfsdk:"queues"`
	EncryptionKey          types.String `tfsdk:"encryption_key"`
	Content                types.String `tfsdk:"content"`
	EnvironmentWO          types.String `tfsdk:"environment_wo"`
	EnvironmentWOVersion   types.Int64  `tfsdk:"environment_wo_version"`
	EncryptionKeyWO        types.String `tfsdk:"encryption_key_wo"`
	EncryptionKeyWOVersion types.Int64  `tfsdk:"encryption_key_wo_version"`
}

func (r *siteEnvironmentResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_site_environment"
}

func (r *siteEnvironmentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages the entire `.env` file of a Laravel Forge site. Import with `organization/server_id/site_id`. Import keeps the file contents out of state until you configure `environment`. Destroy leaves the file in place.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{
				Validators:          segmentValidators(),
				MarkdownDescription: "Organization slug.",
				Required:            true,
				PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"server_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the server the site belongs to.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"site_id": schema.Int64Attribute{
				Validators:          positiveIDValidators(),
				MarkdownDescription: "ID of the site whose environment is managed.",
				Required:            true,
				PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
			},
			"environment": schema.StringAttribute{
				MarkdownDescription: "Complete `.env` contents. This value and `content` are stored in state. Set exactly one of `environment` or `environment_wo`.",
				Optional:            true,
				Sensitive:           true,
			},
			"environment_wo": schema.StringAttribute{
				MarkdownDescription: "Complete `.env` contents. This write-only alternative requires OpenTofu or Terraform 1.11 or later. No file contents are stored in state and drift cannot be detected automatically.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"environment_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision required with `environment_wo`. Increment to write a changed file or correct drift.",
				Optional:            true,
			},
			"encryption_key_wo": schema.StringAttribute{
				MarkdownDescription: "Write-only alternative to `encryption_key`. Requires OpenTofu or Terraform 1.11 or later.",
				Optional:            true, Sensitive: true, WriteOnly: true,
			},
			"encryption_key_wo_version": schema.Int64Attribute{
				MarkdownDescription: "Positive revision required with `encryption_key_wo`. Increment to rotate the deployment key.",
				Optional:            true,
			},
			"cache": schema.BoolAttribute{
				MarkdownDescription: "Whether to cache the configuration after updating the environment.",
				Optional:            true,
			},
			"queues": schema.BoolAttribute{
				MarkdownDescription: "Whether to restart the site's queues after updating the environment.",
				Optional:            true,
			},
			"encryption_key": schema.StringAttribute{
				MarkdownDescription: "Value of `LARAVEL_ENV_ENCRYPTION_KEY` made available during deployments. Stored in state. Prefer `encryption_key_wo`.",
				Optional:            true,
				Sensitive:           true,
			},
			"content": schema.StringAttribute{
				MarkdownDescription: "Current `.env` file contents, available only when using `environment`.",
				Computed:            true,
				Sensitive:           true,
			},
		},
	}
}

func (r *siteEnvironmentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func (r *siteEnvironmentResource) path(m *siteEnvironmentResourceModel) string {
	return siteWritePath(m.Organization, m.ServerID, m.SiteID) + "/environment"
}

func (m siteEnvironmentResourceModel) validate(d *diag.Diagnostics) {
	if !m.Environment.IsUnknown() && !m.EnvironmentWO.IsUnknown() && m.Environment.IsNull() == m.EnvironmentWO.IsNull() {
		d.AddError("Invalid environment selection", "Set exactly one of environment or environment_wo.")
	}
	if configured(m.EncryptionKey) && configured(m.EncryptionKeyWO) {
		d.AddError("Conflicting deployment keys", "Set only one of encryption_key or encryption_key_wo.")
	}
	// Avoid CLI source excerpts for the file and key attributes.
	var pairs diag.Diagnostics
	validateWriteOnlyPair(&pairs, "environment_wo", m.EnvironmentWO, m.EnvironmentWOVersion)
	validateWriteOnlyPair(&pairs, "encryption_key_wo", m.EncryptionKeyWO, m.EncryptionKeyWOVersion)
	for _, issue := range pairs.Errors() {
		d.AddError(issue.Summary(), issue.Detail())
	}
}

func (r *siteEnvironmentResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config siteEnvironmentResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if !resp.Diagnostics.HasError() {
		config.validate(&resp.Diagnostics)
	}
}

func (r *siteEnvironmentResource) readContent(ctx context.Context, m *siteEnvironmentResourceModel) (string, error) {
	var a siteEnvironmentAttributes
	if _, err := r.client.Get(ctx, r.path(m), &a); err != nil {
		return "", err
	}
	if a.Content == nil {
		return "", fmt.Errorf("missing file contents in Forge environment response")
	}
	return *a.Content, nil
}

func (m *siteEnvironmentResourceModel) recordContents(actual string) {
	m.EnvironmentWO, m.EncryptionKeyWO = types.StringNull(), types.StringNull()
	m.Content = types.StringNull()
	// Import and write-only reads must never copy the file to state.
	if configured(m.Environment) && m.EnvironmentWOVersion.IsNull() {
		m.Content = types.StringValue(actual)
		if !sameFileContents(m.Environment.ValueString(), actual) {
			m.Environment = m.Content
		}
	}
}

func (m siteEnvironmentResourceModel) desiredFile() types.String {
	if configured(m.EnvironmentWO) {
		return m.EnvironmentWO
	}
	return m.Environment
}

func (m siteEnvironmentResourceModel) desiredKey() types.String {
	if configured(m.EncryptionKeyWO) {
		return m.EncryptionKeyWO
	}
	return m.EncryptionKey
}

func (r *siteEnvironmentResource) write(ctx context.Context, m *siteEnvironmentResourceModel, prior *siteEnvironmentResourceModel) error {
	file := m.desiredFile().ValueString()
	key := m.desiredKey()
	changeKey := configured(key)
	if prior != nil {
		sameFile := m.desiredFile().Equal(prior.Environment) || configured(m.EnvironmentWO) && m.EnvironmentWOVersion.Equal(prior.EnvironmentWOVersion)
		changeKey = !key.Equal(prior.EncryptionKey) || configured(prior.EncryptionKeyWOVersion)
		if configured(m.EncryptionKeyWOVersion) && m.EncryptionKeyWOVersion.Equal(prior.EncryptionKeyWOVersion) {
			changeKey = false
		}
		// Switching to write-only arguments with the same values only
		// changes state. Do not restart queues or repeat cache operations.
		onlyFile := !changeKey && m.Queues.Equal(prior.Queues) && m.Cache.Equal(prior.Cache)
		if sameFile && onlyFile {
			m.EnvironmentWO, m.EncryptionKeyWO = types.StringNull(), types.StringNull()
			m.Content = types.StringNull()
			if configured(m.Environment) {
				m.Content = prior.Content
			}
			return nil
		}
		// Every PUT includes the file. Check both unchanged files and
		// explicit edits with a readable baseline before replacing it.
		if sameFile || configured(prior.Environment) {
			latest, err := r.readContent(ctx, m)
			if err != nil {
				return err
			}
			switch {
			case sameFileContents(file, latest):
				// Preserve Forge's exact line endings on unrelated changes.
				file = latest
				if onlyFile {
					m.recordContents(latest)
					return nil
				}
			case sameFile && configured(m.EnvironmentWO):
				return fmt.Errorf("the file differs from environment_wo. Reconcile it or review a plan that changes environment_wo_version before overwriting it")
			case !sameFileContents(prior.Environment.ValueString(), latest):
				return fmt.Errorf("the site environment changed after planning. Refresh and review a new plan")
			}
		}
	}
	body := map[string]any{"environment": file}
	if configured(m.Cache) {
		body["cache"] = m.Cache.ValueBool()
	}
	if configured(m.Queues) {
		body["queues"] = m.Queues.ValueBool()
	}
	if changeKey {
		body["encryption_key"] = key.ValueStringPointer()
	}
	if _, err := r.client.Write(ctx, "PUT", r.path(m), body, nil); err != nil {
		return err
	}
	return r.client.WaitFor(ctx, func() (bool, error) {
		actual, err := r.readContent(ctx, m)
		if err != nil || !sameFileContents(file, actual) {
			return false, err
		}
		m.recordContents(actual)
		return true, nil
	})
}

func (r *siteEnvironmentResource) apply(ctx context.Context, plan tfsdk.Plan, config tfsdk.Config, prior *siteEnvironmentResourceModel, state *tfsdk.State, d *diag.Diagnostics) {
	var m siteEnvironmentResourceModel
	d.Append(plan.Get(ctx, &m)...)
	validateSiteItemScope(d, m.Organization, m.ServerID, m.SiteID)
	if d.HasError() {
		return
	}
	if m.Organization.IsUnknown() || m.ServerID.IsUnknown() || m.SiteID.IsUnknown() ||
		m.Environment.IsUnknown() || m.EncryptionKey.IsUnknown() || m.Cache.IsUnknown() || m.Queues.IsUnknown() ||
		m.EnvironmentWOVersion.IsUnknown() || m.EncryptionKeyWOVersion.IsUnknown() {
		d.AddError("Incomplete site environment", "Resolve all file and key arguments before writing the environment.")
		return
	}
	var old siteEnvironmentResourceModel
	if prior != nil {
		old = *prior
		if !m.Organization.Equal(old.Organization) || !m.ServerID.Equal(old.ServerID) || !m.SiteID.Equal(old.SiteID) {
			d.AddError("Unexpected environment scope", "Refresh and review the organization, server and site before updating.")
			return
		}
	}
	// Only write-only values come from configuration. A newly planned
	// revision must match the one supplied with its value at apply.
	readValue := func(name string, version, previous types.Int64) types.String {
		var value types.String
		if configured(version) {
			var supplied types.Int64
			d.Append(config.GetAttribute(ctx, path.Root(name+"_version"), &supplied)...)
			d.Append(config.GetAttribute(ctx, path.Root(name), &value)...)
			if value.IsUnknown() || !version.Equal(previous) && !version.Equal(supplied) {
				d.AddAttributeError(path.Root(name+"_version"), "Unconfirmed write-only value", "Supply the value with its planned revision and review a new plan.")
			}
		}
		return value
	}
	m.EnvironmentWO = readValue("environment_wo", m.EnvironmentWOVersion, old.EnvironmentWOVersion)
	m.EncryptionKeyWO = types.StringNull()
	if configured(m.EncryptionKeyWOVersion) && m.EncryptionKeyWOVersion.Equal(old.EncryptionKeyWOVersion) && m.EncryptionKey.IsNull() {
		// An unchanged key is never needed for the complete file PUT.
		check := m
		check.EncryptionKeyWOVersion = types.Int64Null()
		check.validate(d)
	} else {
		m.EncryptionKeyWO = readValue("encryption_key_wo", m.EncryptionKeyWOVersion, old.EncryptionKeyWOVersion)
		m.validate(d)
	}
	if d.HasError() {
		return
	}
	if err := r.write(ctx, &m, prior); err != nil {
		d.AddError("Unable to set Forge site environment", err.Error())
		return
	}
	d.Append(state.Set(ctx, &m)...)
}

func (r *siteEnvironmentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	r.apply(ctx, req.Plan, req.Config, nil, &resp.State, &resp.Diagnostics)
}

func (r *siteEnvironmentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state siteEnvironmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}

	content, err := r.readContent(ctx, &state)
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge site environment", err.Error())
		return
	}
	state.recordContents(content)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *siteEnvironmentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var prior siteEnvironmentResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if !resp.Diagnostics.HasError() {
		r.apply(ctx, req.Plan, req.Config, &prior, &resp.State, &resp.Diagnostics)
	}
}

// Delete is a no-op: a site's .env always exists, so there is nothing to
// destroy. Removing the resource just stops Terraform managing the contents.
func (r *siteEnvironmentResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
}

// ImportState accepts "organization/server_id/site_id".
func (r *siteEnvironmentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importOrgIDs(ctx, req, resp, "server_id", "site_id")
}
