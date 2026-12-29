package provider

import (
	"context"
	"fmt"
	"strings"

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
	_ resource.ResourceWithConfigure      = (*sslCertificateResource)(nil)
	_ resource.ResourceWithValidateConfig = (*sslCertificateResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*sslCertificateResource)(nil)
	_ resource.ResourceWithImportState    = (*sslCertificateResource)(nil)
	_ resource.ResourceWithUpgradeState   = (*sslCertificateResource)(nil)
)

// NewSSLCertificateResource manages an individual domain certificate.
func NewSSLCertificateResource() resource.Resource {
	return &sslCertificateResource{}
}

type sslCertificateResource struct {
	client *client.Client
}

type sslCertificateAttributes struct {
	Type               string  `json:"type"`
	VerificationMethod *string `json:"verification_method"`
	KeyType            *string `json:"key_type"`
	PreferredChain     *string `json:"preferred_chain"`
	RequestStatus      *string `json:"request_status"`
	Status             *string `json:"status"`
	Active             bool    `json:"active"`
	CreatedAt          *string `json:"created_at"`
	UpdatedAt          *string `json:"updated_at"`

	// Earlier responses included these fields, current ones omit them.
	Domain   *string `json:"domain"`
	Existing *bool   `json:"existing"`
}

func (a sslCertificateAttributes) existing() bool {
	if a.Existing != nil {
		return *a.Existing
	}
	return a.Type == "existing"
}

type sslCertificateResourceModel struct {
	Organization types.String `tfsdk:"organization"`
	ServerID     types.Int64  `tfsdk:"server_id"`
	SiteID       types.Int64  `tfsdk:"site_id"`
	DomainID     types.Int64  `tfsdk:"domain_id"`
	ID           types.Int64  `tfsdk:"id"`

	Type                         types.String `tfsdk:"type"`
	Enable                       types.Bool   `tfsdk:"enable"`
	LetsEncrypt                  types.Object `tfsdk:"letsencrypt"`
	ExistingCertificate          types.Object `tfsdk:"existing_certificate"`
	ExistingCertificateWO        types.Object `tfsdk:"existing_certificate_wo"`
	ExistingCertificateWOVersion types.Int64  `tfsdk:"existing_certificate_wo_version"`
	CSR                          types.Object `tfsdk:"csr"`
	Clone                        types.Object `tfsdk:"clone"`
	CloneTransition              types.Object `tfsdk:"clone_transition"`

	// Deprecated flat arguments are accepted for existing configurations.
	Domain           types.String `tfsdk:"domain"`
	Key              types.String `tfsdk:"key"`
	Certificate      types.String `tfsdk:"certificate"`
	CertificateID    types.Int64  `tfsdk:"certificate_id"`
	Country          types.String `tfsdk:"country"`
	State            types.String `tfsdk:"state"`
	City             types.String `tfsdk:"city"`
	OrganizationName types.String `tfsdk:"organization_name"`
	Department       types.String `tfsdk:"department"`

	CertificateType    types.String `tfsdk:"certificate_type"`
	VerificationMethod types.String `tfsdk:"verification_method"`
	KeyType            types.String `tfsdk:"key_type"`
	PreferredChain     types.String `tfsdk:"preferred_chain"`
	RequestStatus      types.String `tfsdk:"request_status"`
	Status             types.String `tfsdk:"status"`
	Active             types.Bool   `tfsdk:"active"`
	Existing           types.Bool   `tfsdk:"existing"`
	CreatedAt          types.String `tfsdk:"created_at"`
	UpdatedAt          types.String `tfsdk:"updated_at"`
}

func (r *sslCertificateResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_ssl_certificate"
}

func certificateUpload(writeOnly bool) schema.SingleNestedAttribute {
	description := "Private key and certificate chain for `type = \"existing\"`. These sensitive values remain in state. Use `existing_certificate_wo` on supported clients."
	if writeOnly {
		description = "Write-only key and certificate chain for `type = \"existing\"`. Requires OpenTofu or Terraform 1.11 or later and `existing_certificate_wo_version`. The first revision adopts the current certificate when importing or switching from stored inputs."
	}
	return schema.SingleNestedAttribute{
		MarkdownDescription: description, Optional: true, WriteOnly: writeOnly, Sensitive: true,
		Attributes: map[string]schema.Attribute{
			"key":         schema.StringAttribute{MarkdownDescription: "Private key in PEM format.", Required: true, Sensitive: true, WriteOnly: writeOnly},
			"certificate": schema.StringAttribute{MarkdownDescription: "PEM certificate chain, including intermediates.", Required: true, Sensitive: true, WriteOnly: writeOnly},
		},
	}
}

func (r *sslCertificateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	scopeID := func(description string) schema.Int64Attribute {
		return schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: description, Required: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()}}
	}
	legacy := func(replacement string, secret bool) schema.StringAttribute {
		return schema.StringAttribute{MarkdownDescription: "Legacy creation input. Use `" + replacement + "`.", Optional: true, Sensitive: secret, DeprecationMessage: "Use " + replacement + " instead."}
	}
	domain := legacy("csr.domain", false)
	domain.Computed = true
	resp.Schema = schema.Schema{
		Version:             1,
		MarkdownDescription: "Manages a Laravel Forge SSL/TLS certificate on one domain. Changing issuance parameters replaces the certificate. Changing `enable` uses Forge's activation actions in place. Import with `organization/server_id/site_id/domain_id/id`. To identify a known clone, append `/clone/source_certificate_id`. For an existing import with an unknown origin, use `clone_transition` before changing to `clone`. Forge does not return the original key, CSR parameters or clone source. Omit those inputs to manage only activation after import. A first set of previously unreadable inputs is adopted without reissuing. Use an explicit replacement to rotate at adoption.",
		Attributes: map[string]schema.Attribute{
			"organization": schema.StringAttribute{Validators: segmentValidators(), MarkdownDescription: "Organization slug.", Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}},
			"server_id":    scopeID("ID of the hosting server."),
			"site_id":      scopeID("ID of the site."),
			"domain_id":    scopeID("ID of the domain receiving the certificate."),
			"id":           schema.Int64Attribute{MarkdownDescription: "Certificate ID.", Computed: true, PlanModifiers: []planmodifier.Int64{int64planmodifier.UseStateForUnknown()}},
			"type":         schema.StringAttribute{MarkdownDescription: "Creation method. Use `letsencrypt`, `csr`, `existing` or `clone`. Deprecated `new` selects `csr` when CSR subject fields are provided and `letsencrypt` otherwise.", Required: true},
			"enable":       schema.BoolAttribute{MarkdownDescription: "Manage activation on this domain. Only one certificate can be active. Omit to keep Forge's activation policy. If DNS verification or external signing is pending, apply again after installation.", Optional: true},
			"letsencrypt": schema.SingleNestedAttribute{
				MarkdownDescription: "Options for an automatically issued Let's Encrypt certificate.", Optional: true,
				Attributes: map[string]schema.Attribute{
					"verification_method": schema.StringAttribute{MarkdownDescription: "Challenge method, `dns-01` or `http-01`.", Optional: true},
					"key_type":            schema.StringAttribute{MarkdownDescription: "Private key type, `ecdsa` or `rsa`.", Optional: true},
					"preferred_chain":     schema.StringAttribute{MarkdownDescription: "Preferred trust chain. Forge accepts `ISRG Root X1`.", Optional: true},
				},
			},
			"existing_certificate":            certificateUpload(false),
			"existing_certificate_wo":         certificateUpload(true),
			"existing_certificate_wo_version": schema.Int64Attribute{MarkdownDescription: "Positive revision of `existing_certificate_wo`. Increment an established revision to replace the certificate with new material.", Optional: true},
			"csr": schema.SingleNestedAttribute{
				MarkdownDescription: "Subject of the certificate signing request. Signing and installation of the returned certificate take place outside this resource.", Optional: true,
				Attributes: map[string]schema.Attribute{
					"domain":       schema.StringAttribute{MarkdownDescription: "Primary domain for the signing request.", Required: true},
					"sans":         schema.StringAttribute{MarkdownDescription: "Comma-separated Subject Alternative Names.", Optional: true},
					"country":      schema.StringAttribute{MarkdownDescription: "Country code.", Optional: true},
					"state":        schema.StringAttribute{MarkdownDescription: "State or province.", Optional: true},
					"city":         schema.StringAttribute{MarkdownDescription: "City or locality.", Optional: true},
					"organization": schema.StringAttribute{MarkdownDescription: "Organization named in the certificate.", Optional: true},
					"department":   schema.StringAttribute{MarkdownDescription: "Department or organizational unit.", Optional: true},
				},
			},
			"clone": schema.SingleNestedAttribute{MarkdownDescription: "Certificate to copy from another Forge site.", Optional: true, Attributes: map[string]schema.Attribute{
				"certificate_id": schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "Source certificate ID.", Required: true},
			}},
			"clone_transition": schema.SingleNestedAttribute{
				MarkdownDescription: "One-time decision for an imported certificate whose clone origin is unknown. Use `action = \"adopt\"` to declare an existing clone without issuing it, or `action = \"replace\"` to issue a new clone. Set `certificate_id` to the installed certificate's ID, and `clone.certificate_id` to the source ID. Remove this local decision after applying it.",
				Optional:            true,
				Attributes: map[string]schema.Attribute{
					"action":         schema.StringAttribute{MarkdownDescription: "Choose `adopt` or `replace`.", Required: true},
					"certificate_id": schema.Int64Attribute{Validators: positiveIDValidators(), MarkdownDescription: "ID of the currently installed certificate that this decision applies to.", Required: true},
				},
			},
			"domain":              domain,
			"key":                 legacy("existing_certificate.key", true),
			"certificate":         legacy("existing_certificate.certificate", true),
			"certificate_id":      schema.Int64Attribute{MarkdownDescription: "Legacy source certificate ID. Use `clone.certificate_id`.", Optional: true, DeprecationMessage: "Use clone.certificate_id instead."},
			"country":             legacy("csr.country", false),
			"state":               legacy("csr.state", false),
			"city":                legacy("csr.city", false),
			"organization_name":   legacy("csr.organization", false),
			"department":          legacy("csr.department", false),
			"certificate_type":    schema.StringAttribute{MarkdownDescription: "Type reported by Forge. Cloned certificates can have a different type from the creation method.", Computed: true},
			"verification_method": schema.StringAttribute{MarkdownDescription: "Let's Encrypt verification method reported by Forge.", Computed: true},
			"key_type":            schema.StringAttribute{MarkdownDescription: "Let's Encrypt key type reported by Forge.", Computed: true},
			"preferred_chain":     schema.StringAttribute{MarkdownDescription: "Preferred chain reported by Forge.", Computed: true},
			"request_status":      schema.StringAttribute{MarkdownDescription: "Certificate request progress.", Computed: true},
			"status":              schema.StringAttribute{MarkdownDescription: "Installation status.", Computed: true},
			"active":              schema.BoolAttribute{MarkdownDescription: "Whether this certificate is currently active.", Computed: true},
			"existing":            schema.BoolAttribute{MarkdownDescription: "Compatibility flag derived from the certificate type.", Computed: true, DeprecationMessage: "Use certificate_type instead."},
			"created_at":          schema.StringAttribute{MarkdownDescription: "Creation timestamp.", Computed: true},
			"updated_at":          schema.StringAttribute{MarkdownDescription: "Last update timestamp.", Computed: true},
		},
	}
}

func (r *sslCertificateResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Resource Configure Type", fmt.Sprintf("Expected *client.Client, got %T.", req.ProviderData))
		return
	}
	r.client = c
}

func (m sslCertificateResourceModel) basePath() string {
	return fmt.Sprintf("%s/domains/%d/certificates", siteWritePath(m.Organization, m.ServerID, m.SiteID), m.DomainID.ValueInt64())
}

func (m sslCertificateResourceModel) itemPath() string {
	return fmt.Sprintf("%s/%d", m.basePath(), m.ID.ValueInt64())
}

func (r *sslCertificateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan, cfg sslCertificateResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// The upload may be write-only. Only the request body sees the config.
	body, err := cfg.createBody()
	if err != nil {
		resp.Diagnostics.AddError("Invalid SSL certificate configuration", err.Error())
		return
	}
	idStr, err := r.client.Write(ctx, "POST", plan.basePath(), body, nil)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create Forge SSL certificate", err.Error())
		return
	}
	id, err := orgNumericID(idStr)
	if err != nil {
		resp.Diagnostics.AddError("Unexpected certificate ID", "Forge accepted creation without returning a valid certificate ID. Check the certificates for this domain and import the new certificate before retrying to avoid duplicate issuance.")
		return
	}
	plan.ID = types.Int64Value(id)
	// Preserve the ID and the non-write-only inputs if a subsequent action
	// fails. A partially created certificate must be recoverable.
	plan.applyAttributes(sslCertificateAttributes{Type: cfg.kind()})
	err = r.waitForCertificate(ctx, &plan, true, false)
	if retainAcceptedCreate(ctx, req, resp, plan.ID, plan.Status, err, "Check certificate issuance and any DNS or signing steps. Activation has not run. Apply again once issuance finishes.") {
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read Forge SSL certificate", err.Error())
	} else if err := r.reconcile(ctx, &plan, &resp.Diagnostics); err != nil {
		if retainInterruptedConfirmation(ctx, req, resp, plan.ID, plan.Status, err, pendingAction, "Check certificate activation after the next refresh.") {
			return
		}
		resp.Diagnostics.AddError("Unable to reconcile Forge SSL certificate", err.Error())
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *sslCertificateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sslCertificateResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.DomainID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}
	// A v0 import can lack a creation method entirely. Record the missing
	// provenance before reading the underlying type, which is not the method.
	if state.Type.IsNull() && resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, sslCertificateImportedKey, []byte("true"))...)
	}
	err := r.readInto(ctx, &state)
	status := state.Status
	if state.pendingExternalStep() {
		// Publish DNS and CSR details so the external step can proceed.
		status = types.StringNull()
	}
	if retainCheckedRead(ctx, req, resp, state.CertificateType.ValueString() != "", status, err) {
		return
	}
	if err != nil {
		if client.NotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read Forge SSL certificate", err.Error())
		return
	}
	if !state.Enable.IsNull() && !state.pendingExternalStep() {
		state.Enable = state.Active
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *sslCertificateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, prior sslCertificateResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if plan.Enable.IsNull() || plan.Enable.Equal(prior.Enable) {
		// Moving inputs between representations is entirely local. Preserve
		// prior observations even for failed or pending certificates.
		plan.CertificateType, plan.VerificationMethod = prior.CertificateType, prior.VerificationMethod
		plan.KeyType, plan.PreferredChain = prior.KeyType, prior.PreferredChain
		plan.RequestStatus, plan.Status = prior.RequestStatus, prior.Status
		plan.Active, plan.Existing = prior.Active, prior.Existing
		plan.CreatedAt, plan.UpdatedAt = prior.CreatedAt, prior.UpdatedAt
		if plan.Domain.IsUnknown() {
			plan.Domain = prior.Domain
		}
	} else if err := r.waitForCertificate(ctx, &plan, false, false); err != nil {
		resp.Diagnostics.AddError("Unable to read Forge SSL certificate", err.Error())
	} else if err := r.reconcile(ctx, &plan, &resp.Diagnostics); err != nil {
		resp.Diagnostics.AddError("Unable to reconcile Forge SSL certificate", err.Error())
	}
	if !resp.Diagnostics.HasError() {
		resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
		if !resp.Diagnostics.HasError() && resp.Private != nil && prior.kind() != "clone" && plan.kind() == "clone" {
			resp.Diagnostics.Append(resp.Private.SetKey(ctx, sslCertificateImportedKey, nil)...)
		}
	}
}

// A CSR or DNS challenge can require user intervention. Waiting for that
// intervention would prevent Terraform from creating dependent DNS records.
func (m sslCertificateResourceModel) pendingExternalStep() bool {
	switch m.Status.ValueString() {
	case "", "installing":
		return m.kind() == "csr" || m.RequestStatus.ValueString() == "verifying" && m.VerificationMethod.ValueString() == "dns-01"
	default:
		return false
	}
}

func (r *sslCertificateResource) waitForCertificate(ctx context.Context, m *sslCertificateResourceModel, created, afterAction bool) error {
	return r.client.WaitFor(ctx, func() (bool, error) {
		if err := r.readInto(ctx, m); err != nil {
			if created && !afterAction && client.NotFound(err) {
				return false, nil
			}
			return false, err
		}
		// A representation-only change, including adoption of write-only
		// values, needs no action even if an old issuance has failed.
		if !created && !afterAction && (m.Enable.IsNull() || m.Enable.Equal(m.Active)) {
			return true, nil
		}
		status := m.Status.ValueString()
		if strings.HasPrefix(status, "failed") || status == "removing" || status == "deleting" {
			return false, fmt.Errorf("certificate %d entered Forge status %s", m.ID.ValueInt64(), status)
		}
		if !afterAction && m.pendingExternalStep() {
			return true, nil
		}
		switch status {
		case "installing", "enabling", "disabling", "updating":
			return false, nil
		}
		return !afterAction || m.Active.Equal(m.Enable), nil
	})
}

func (r *sslCertificateResource) reconcile(ctx context.Context, m *sslCertificateResourceModel, diags *diag.Diagnostics) error {
	if m.Enable.IsNull() || m.Enable.Equal(m.Active) {
		return nil
	}
	if m.pendingExternalStep() {
		diags.AddWarning("Certificate activation pending", "Complete DNS verification or external signing, then apply again after installation.")
		return nil
	}
	action := "disable"
	if m.Enable.ValueBool() {
		action = "enable"
	}
	if _, err := r.client.Write(ctx, "POST", m.itemPath()+"/actions", map[string]any{"action": action}, nil); err != nil {
		return fmt.Errorf("unable to %s certificate: %w", action, err)
	}
	return r.waitForCertificate(ctx, m, false, true)
}

func (r *sslCertificateResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state sslCertificateResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	validateSiteItemScope(&resp.Diagnostics, state.Organization, state.ServerID, state.SiteID, state.DomainID, state.ID)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteAndWait(ctx, state.itemPath()); err != nil {
		resp.Diagnostics.AddError("Unable to delete Forge SSL certificate", err.Error())
	}
}

const sslCertificateImportedKey = "certificate_imported"

func (r *sslCertificateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.Split(req.ID, "/")
	var source int64
	if len(parts) == 7 && parts[5] == "clone" {
		id, err := orgNumericID(parts[6])
		target, _ := orgNumericID(parts[4])
		if err != nil || id == target {
			resp.Diagnostics.AddError("Invalid clone source", "Append /clone/source_certificate_id using a positive source ID different from the installed certificate ID.")
			return
		}
		source = id
		req.ID = strings.Join(parts[:5], "/")
	}
	importOrgIDs(ctx, req, resp, "server_id", "site_id", "domain_id", "id")
	if resp.Diagnostics.HasError() {
		return
	}
	if source > 0 {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("type"), "clone")...)
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("clone").AtName("certificate_id"), source)...)
	} else if resp.Private != nil {
		resp.Diagnostics.Append(resp.Private.SetKey(ctx, sslCertificateImportedKey, []byte("true"))...)
	}
}

func (r *sslCertificateResource) readInto(ctx context.Context, m *sslCertificateResourceModel) error {
	var a sslCertificateAttributes
	if err := readNumericItem(ctx, r.client, m.itemPath(), m.ID, &a, "certificates"); err != nil {
		return err
	}
	m.applyAttributes(a)
	return nil
}

func (m *sslCertificateResourceModel) applyAttributes(a sslCertificateAttributes) {
	// Keep the configured creation method (including clone and legacy new).
	if m.Type.IsNull() || m.Type.IsUnknown() {
		m.Type = types.StringValue(a.Type)
	}
	if m.Domain.IsNull() || m.Domain.IsUnknown() || m.Domain.ValueString() == "" {
		m.Domain = types.StringPointerValue(a.Domain)
		if domain, ok := m.CSR.Attributes()["domain"].(types.String); ok && !domain.IsNull() {
			m.Domain = domain
		}
	}
	m.CertificateType = types.StringValue(a.Type)
	m.VerificationMethod = types.StringPointerValue(a.VerificationMethod)
	m.KeyType = types.StringPointerValue(a.KeyType)
	m.PreferredChain = types.StringPointerValue(a.PreferredChain)
	m.RequestStatus = types.StringPointerValue(a.RequestStatus)
	m.Status = types.StringPointerValue(a.Status)
	m.Active = types.BoolValue(a.Active)
	m.Existing = types.BoolValue(a.existing())
	m.CreatedAt = types.StringPointerValue(a.CreatedAt)
	m.UpdatedAt = types.StringPointerValue(a.UpdatedAt)
}
