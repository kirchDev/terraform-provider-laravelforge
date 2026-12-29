package provider

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Both Composer and npm require a secret on every POST and PUT. Validate
// the pair at plan time, including replacements, before Forge is changed.
func validateSiteCredential(name string, legacy, wo types.String, revision types.Int64, suggestWO bool, diags *diag.Diagnostics) {
	if legacy.IsNull() == wo.IsNull() {
		diags.AddAttributeError(path.Root(name), "Invalid credential", fmt.Sprintf("Configure exactly one of %s or %s_wo.", name, name))
	}
	if wo.IsNull() != revision.IsNull() || (!revision.IsNull() && !revision.IsUnknown() && revision.ValueInt64() < 1) {
		diags.AddAttributeError(path.Root(name+"_wo_version"), "Invalid credential revision", fmt.Sprintf("Set %s_wo and a positive %s_wo_version together.", name, name))
	}
	if (!legacy.IsNull() && !legacy.IsUnknown() && legacy.ValueString() == "") || (!wo.IsNull() && !wo.IsUnknown() && wo.ValueString() == "") {
		diags.AddAttributeError(path.Root(name), "Empty credential", "The credential must not be empty.")
	}
	if suggestWO && !legacy.IsNull() && wo.IsNull() {
		diags.AddAttributeWarning(path.Root(name), "Credential stored in state", fmt.Sprintf("Use %s_wo and %s_wo_version to keep the value out of new plans and state. Switching updates the credential in place.", name, name))
	}
}

func siteCredentialValue(ctx context.Context, cfg tfsdk.Config, name string, legacy types.String, revision types.Int64, diags *diag.Diagnostics) string {
	var wo types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root(name+"_wo"), &wo)...)
	if diags.HasError() {
		return ""
	}
	validateSiteCredential(name, legacy, wo, revision, false, diags)
	if legacy.IsUnknown() || wo.IsUnknown() || revision.IsUnknown() {
		diags.AddError("Unknown credential", "Provide a known credential and revision before applying.")
	}
	if !wo.IsNull() {
		return wo.ValueString()
	}
	return legacy.ValueString()
}
