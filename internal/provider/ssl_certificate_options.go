package provider

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func (m sslCertificateResourceModel) legacySubject() bool {
	return !m.Country.IsNull() || !m.State.IsNull() || !m.City.IsNull() || !m.OrganizationName.IsNull() || !m.Department.IsNull()
}

func (m sslCertificateResourceModel) kind() string {
	if m.Type.ValueString() != "new" {
		return m.Type.ValueString()
	}
	if !m.CSR.IsNull() || m.legacySubject() {
		return "csr"
	}
	return "letsencrypt"
}

// Normalize both generations of configuration before comparing or writing
// them. In particular, "organization" in a CSR is not the organization slug.
func (m sslCertificateResourceModel) options() map[string]attr.Value {
	var options map[string]attr.Value
	switch m.kind() {
	case "letsencrypt":
		options = m.LetsEncrypt.Attributes()
	case "csr":
		if !m.CSR.IsNull() {
			options = m.CSR.Attributes()
		} else {
			options = map[string]attr.Value{"domain": m.Domain, "country": m.Country, "state": m.State, "city": m.City, "organization": m.OrganizationName, "department": m.Department}
		}
	case "existing":
		switch {
		case !m.ExistingCertificateWO.IsNull():
			options = m.ExistingCertificateWO.Attributes()
		case !m.ExistingCertificate.IsNull():
			options = m.ExistingCertificate.Attributes()
		default:
			options = map[string]attr.Value{"key": m.Key, "certificate": m.Certificate}
		}
	case "clone":
		if !m.Clone.IsNull() {
			options = m.Clone.Attributes()
		} else {
			options = map[string]attr.Value{"certificate_id": m.CertificateID}
		}
	}
	for name, value := range options {
		if value.IsNull() {
			delete(options, name)
		}
	}
	return options
}

func (m sslCertificateResourceModel) validateOptions(creating bool) error {
	if m.Type.IsUnknown() {
		return nil
	}
	kind := m.kind()
	switch kind {
	case "letsencrypt", "csr", "existing", "clone":
	default:
		return fmt.Errorf("use letsencrypt, csr, existing or clone as the certificate type")
	}
	if (!m.LetsEncrypt.IsNull() && kind != "letsencrypt") ||
		((!m.CSR.IsNull() || m.legacySubject()) && kind != "csr") ||
		((!m.Clone.IsNull() || !m.CertificateID.IsNull()) && kind != "clone") ||
		((!m.ExistingCertificate.IsNull() || !m.ExistingCertificateWO.IsNull() || !m.Key.IsNull() || !m.Certificate.IsNull()) && kind != "existing") {
		return fmt.Errorf("provide only the options corresponding to the chosen certificate type")
	}
	if (!m.CSR.IsNull() && (m.legacySubject() || !m.Domain.IsNull())) || (!m.Clone.IsNull() && !m.CertificateID.IsNull()) ||
		(!m.ExistingCertificate.IsNull() && !m.ExistingCertificateWO.IsNull()) ||
		((!m.ExistingCertificate.IsNull() || !m.ExistingCertificateWO.IsNull()) && (!m.Key.IsNull() || !m.Certificate.IsNull())) {
		return fmt.Errorf("choose one certificate configuration form without mixing nested, write-only and legacy arguments")
	}
	revision := m.ExistingCertificateWOVersion
	if m.ExistingCertificateWO.IsNull() != revision.IsNull() || (!revision.IsNull() && !revision.IsUnknown() && revision.ValueInt64() < 1) {
		return fmt.Errorf("set existing_certificate_wo and a positive existing_certificate_wo_version together")
	}
	if m.LetsEncrypt.IsUnknown() || m.CSR.IsUnknown() || m.Clone.IsUnknown() || m.ExistingCertificate.IsUnknown() || m.ExistingCertificateWO.IsUnknown() {
		return nil
	}
	options := m.options()
	if creating || len(options) > 0 {
		switch kind {
		case "csr":
			if options["domain"] == nil {
				return fmt.Errorf("a new signing request requires csr.domain")
			}
		case "existing":
			if options["key"] == nil || options["certificate"] == nil {
				return fmt.Errorf("provide both the private key and the certificate chain in existing_certificate or existing_certificate_wo")
			}
		case "clone":
			if options["certificate_id"] == nil {
				return fmt.Errorf("a new clone requires clone.certificate_id")
			}
		}
	}
	for name, value := range options {
		if value.IsUnknown() {
			continue
		}
		if name == "certificate_id" {
			if value.(types.Int64).ValueInt64() < 1 {
				return fmt.Errorf("clone.certificate_id must be a positive integer")
			}
			continue
		}
		s := value.(types.String).ValueString()
		switch {
		case name == "verification_method" && s != "http-01" && s != "dns-01":
			return fmt.Errorf("letsencrypt.verification_method must be http-01 or dns-01")
		case name == "key_type" && s != "ecdsa" && s != "rsa":
			return fmt.Errorf("letsencrypt.key_type must be ecdsa or rsa")
		case name == "preferred_chain" && s != "ISRG Root X1":
			return fmt.Errorf("letsencrypt.preferred_chain must be ISRG Root X1 or null")
		case (name == "key" || name == "certificate" || name == "domain") && strings.TrimSpace(s) == "":
			return fmt.Errorf("%s must not be empty", name)
		}
	}
	return nil
}

func (m sslCertificateResourceModel) createBody() (map[string]any, error) {
	if err := m.validateOptions(true); err != nil {
		return nil, err
	}
	if m.Type.IsUnknown() || m.Enable.IsUnknown() || m.LetsEncrypt.IsUnknown() || m.CSR.IsUnknown() || m.Clone.IsUnknown() || m.ExistingCertificate.IsUnknown() || m.ExistingCertificateWO.IsUnknown() || m.ExistingCertificateWOVersion.IsUnknown() {
		return nil, fmt.Errorf("certificate options must be known before applying")
	}
	kind := m.kind()
	body := map[string]any{"type": kind}
	if !m.Enable.IsNull() {
		body["enable"] = m.Enable.ValueBool()
	}
	values := map[string]any{}
	for name, value := range m.options() {
		if value.IsUnknown() {
			return nil, fmt.Errorf("%s must be known before applying", name)
		}
		switch v := value.(type) {
		case types.Int64:
			values[name] = v.ValueInt64()
		case types.String:
			values[name] = v.ValueString()
		}
	}
	if len(values) > 0 || !m.LetsEncrypt.IsNull() {
		body[kind] = values
	}
	return body, nil
}

func (r *sslCertificateResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var cfg sslCertificateResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	validateSiteItemScope(&resp.Diagnostics, cfg.Organization, cfg.ServerID, cfg.SiteID, cfg.DomainID)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := cfg.validateOptions(false); err != nil {
		resp.Diagnostics.AddError("Invalid SSL certificate configuration", err.Error())
	}
	if cfg.Type.ValueString() == "new" {
		resp.Diagnostics.AddAttributeWarning(path.Root("type"), "Deprecated certificate type", "Use "+cfg.kind()+" instead of new.")
	}
	if req.ClientCapabilities.WriteOnlyAttributesAllowed && (!cfg.Key.IsNull() || !cfg.ExistingCertificate.IsNull()) {
		resp.Diagnostics.AddAttributeWarning(path.Root("type"), "Certificate key stored in state", "Use existing_certificate_wo and existing_certificate_wo_version to omit both PEM values from new plans and state.")
	}
}

// An unreadable input cannot be compared after import. Adopting it, switching
// between equivalent representations or opting out of management must never
// destroy the installed certificate. A revision change explicitly rotates it.
func (m sslCertificateResourceModel) replacementField(prior sslCertificateResourceModel) string {
	if m.kind() != prior.kind() {
		// Terraform discards replacement paths whose values are unchanged.
		// With the legacy "new" type a subject selects CSR instead of ACME.
		if m.Type.Equal(prior.Type) {
			for _, field := range []struct {
				name          string
				before, after attr.Value
			}{
				{"csr", prior.CSR, m.CSR}, {"country", prior.Country, m.Country},
				{"state", prior.State, m.State}, {"city", prior.City, m.City},
				{"organization_name", prior.OrganizationName, m.OrganizationName},
				{"department", prior.Department, m.Department},
			} {
				if !field.before.Equal(field.after) {
					return field.name
				}
			}
		}
		return "type"
	}
	if m.kind() == "existing" {
		if !m.ExistingCertificateWOVersion.IsNull() {
			if !prior.ExistingCertificateWOVersion.IsNull() && !prior.ExistingCertificateWOVersion.Equal(m.ExistingCertificateWOVersion) {
				return "existing_certificate_wo_version"
			}
			return ""
		}
		if !prior.ExistingCertificateWOVersion.IsNull() {
			return ""
		}
	}
	before, after := prior.options(), m.options()
	if m.kind() == "letsencrypt" {
		// Prefer the actual settings, including defaults chosen by Forge.
		before = map[string]attr.Value{"verification_method": prior.VerificationMethod, "key_type": prior.KeyType, "preferred_chain": prior.PreferredChain}
		for k, v := range prior.options() {
			if before[k] == nil || before[k].IsNull() {
				before[k] = v
			}
		}
	}
	if len(before) == 0 || len(after) == 0 {
		return ""
	}
	// A retained CSR object with a removed SAN or subject field expresses
	// an issuance change. Omitting the whole CSR opts out of management.
	if m.kind() == "csr" && !m.CSR.IsNull() {
		for key := range before {
			if after[key] == nil {
				return "csr"
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(after)) {
		desired := after[key]
		// v0 unconditionally overwrote domain with an empty string when
		// Forge stopped echoing it. Recover the user's first supplied name.
		if m.kind() == "csr" && key == "domain" && before[key] == nil {
			continue
		}
		if current := before[key]; current != nil && current.Equal(desired) {
			continue
		}
		switch m.kind() {
		case "letsencrypt":
			return "letsencrypt"
		case "csr":
			if !m.CSR.IsNull() {
				return "csr"
			}
			if key == "organization" {
				return "organization_name"
			}
		case "existing":
			if !m.ExistingCertificate.IsNull() {
				return "existing_certificate"
			}
		case "clone":
			if !m.Clone.IsNull() {
				return "clone"
			}
		}
		return key
	}
	return ""
}

func (r *sslCertificateResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.Plan.Raw.IsNull() {
		return
	}
	var cfg, prior sslCertificateResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &cfg)...)
	if !req.State.Raw.IsNull() {
		resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)
	}
	if resp.Diagnostics.HasError() {
		return
	}
	creating := req.State.Raw.IsNull() || !cfg.Organization.Equal(prior.Organization) || !cfg.ServerID.Equal(prior.ServerID) || !cfg.SiteID.Equal(prior.SiteID) || !cfg.DomainID.Equal(prior.DomainID)
	action, target, err := cfg.cloneDecision()
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("clone_transition"), "Invalid clone decision", err.Error())
		return
	}
	if creating && action == "adopt" {
		resp.Diagnostics.AddError("Cannot adopt a new certificate", "Adoption requires an existing imported certificate at the same organization, server, site and domain. Remove clone_transition before requesting a replacement.")
		return
	}
	if !creating {
		unverified := prior.Type.IsNull()
		if req.Private != nil {
			imported, diags := req.Private.GetKey(ctx, sslCertificateImportedKey)
			resp.Diagnostics.Append(diags...)
			unverified = unverified || len(imported) > 0
		}
		switch {
		case cfg.kind() == "clone" && prior.kind() != "clone" && unverified:
			if action == "" || target != prior.ID.ValueInt64() {
				resp.Diagnostics.AddError("Unknown certificate origin", fmt.Sprintf("Forge does not report whether this certificate was cloned. Set clone_transition with certificate_id = %d and action = \"adopt\" to keep it, or action = \"replace\" to issue a new clone. Supply clone.certificate_id for the source.", prior.ID.ValueInt64()))
				return
			}
			source, ok := cfg.options()["certificate_id"].(types.Int64)
			if !ok || source.IsUnknown() || source.ValueInt64() < 1 || source.ValueInt64() == target {
				resp.Diagnostics.AddError("Missing or invalid clone source", "Provide a known positive clone.certificate_id different from the installed ID.")
				return
			}
			if action == "adopt" {
				// Skip comparison only for this exact, explicit adoption. The
				// next plan compares the now-established clone source normally.
				prior.Type = cfg.Type
			}
		case prior.Type.IsNull():
			resp.Diagnostics.AddError("Unknown certificate type", "Refresh this imported certificate before planning a change to its creation method.")
			return
		case action != "" && !cfg.CloneTransition.Equal(prior.CloneTransition):
			resp.Diagnostics.AddError("Unexpected clone decision", "Only an imported certificate with an unknown origin can use clone_transition. Remove it and review the plan.")
			return
		}
		field := cfg.replacementField(prior)
		if field != "" {
			creating = true
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root(field))
		}
	}
	if err := cfg.validateOptions(creating); err != nil {
		resp.Diagnostics.AddError("Invalid SSL certificate configuration", err.Error())
	}
}

// This provider-only decision never enters a Forge request.
func (m sslCertificateResourceModel) cloneDecision() (string, int64, error) {
	if m.CloneTransition.IsNull() {
		return "", 0, nil
	}
	input := m.CloneTransition.Attributes()
	action, ok := input["action"].(types.String)
	target, hasID := input["certificate_id"].(types.Int64)
	if m.kind() != "clone" || !ok || !hasID || target.ValueInt64() < 1 ||
		(action.ValueString() != "adopt" && action.ValueString() != "replace") {
		return "", 0, fmt.Errorf("set type to clone, action to adopt or replace and certificate_id to the known positive ID of the installed certificate")
	}
	return action.ValueString(), target.ValueInt64(), nil
}
