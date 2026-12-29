package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var siteLaravelMaintenanceIntegration = siteIntegration{slug: "laravel-maintenance", label: "Laravel maintenance mode"}

// NewSiteLaravelMaintenanceResource enables Laravel maintenance mode on one site.
func NewSiteLaravelMaintenanceResource() resource.Resource {
	return &siteIntegrationResource{siteIntegration: siteLaravelMaintenanceIntegration}
}

func siteMaintenanceSchema(attrs map[string]schema.Attribute) string {
	attrs["status_code"] = schema.Int64Attribute{
		MarkdownDescription: "HTTP status returned during maintenance. Choose 304, 307, 410 or 503.",
		Required:            true,
		PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
	}
	attrs["redirect"] = schema.StringAttribute{
		MarkdownDescription: "Optional redirect destination during maintenance.",
		Optional:            true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["secret"] = schema.StringAttribute{
		MarkdownDescription: "Bypass secret. This sensitive argument is stored in state. Use `secret_wo` to avoid saving it.",
		Optional:            true,
		Sensitive:           true,
		PlanModifiers:       []planmodifier.String{stringplanmodifier.RequiresReplace()},
	}
	attrs["secret_wo"] = schema.StringAttribute{
		MarkdownDescription: "Write-only alternative to `secret` for OpenTofu or Terraform 1.11 and later. Supply `secret_wo_version` to track changes. The value is omitted from plans and state.",
		Optional:            true,
		Sensitive:           true,
		WriteOnly:           true,
	}
	attrs["secret_wo_version"] = schema.Int64Attribute{
		MarkdownDescription: "Positive revision of `secret_wo`. Increment to replace the integration and apply a new secret.",
		Optional:            true,
		PlanModifiers:       []planmodifier.Int64{int64planmodifier.RequiresReplace()},
	}
	attrs["status"] = schema.StringAttribute{
		MarkdownDescription: "Transition in progress (`enabling` or `disabling`), otherwise null. This is separate from the configured HTTP status.",
		Computed:            true,
	}
	return " Enabling maintenance makes the application unavailable to normal visitors. Forge omits the HTTP code, secret and redirect on reads. Append the known status code to the import ID, for example `/503`, to retain it. Review the plan before applying other settings after import."
}

func validSiteMaintenanceStatus(status int64) bool {
	switch status {
	case 304, 307, 410, 503:
		return true
	}
	return false
}

func siteMaintenanceBody(ctx context.Context, input siteIntegrationInput, diags *diag.Diagnostics) map[string]any {
	var code, revision types.Int64
	var redirect, secret, secretWO types.String
	diags.Append(input.GetAttribute(ctx, path.Root("status_code"), &code)...)
	diags.Append(input.GetAttribute(ctx, path.Root("redirect"), &redirect)...)
	diags.Append(input.GetAttribute(ctx, path.Root("secret"), &secret)...)
	diags.Append(input.GetAttribute(ctx, path.Root("secret_wo"), &secretWO)...)
	diags.Append(input.GetAttribute(ctx, path.Root("secret_wo_version"), &revision)...)
	if !code.IsUnknown() && !code.IsNull() && !validSiteMaintenanceStatus(code.ValueInt64()) {
		diags.AddAttributeError(path.Root("status_code"), "Invalid maintenance status code", "Choose 304, 307, 410 or 503.")
	}
	validateProcessSecret("secret", secret, secretWO, revision, diags)
	body := map[string]any{"status": code.ValueInt64()}
	if !redirect.IsNull() {
		body["redirect"] = redirect.ValueString()
	}
	if !secretWO.IsNull() {
		secret = secretWO
	}
	if !secret.IsNull() {
		body["secret"] = secret.ValueString()
	}
	return body
}
