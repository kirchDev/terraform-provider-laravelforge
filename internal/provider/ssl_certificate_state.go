package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// Keep the exact v0 wire types independent of future schema changes.
func (r *sslCertificateResource) UpgradeState(_ context.Context) map[int64]resource.StateUpgrader {
	v0 := schema.Schema{Attributes: map[string]schema.Attribute{
		"organization":      schema.StringAttribute{Required: true},
		"server_id":         schema.Int64Attribute{Required: true},
		"site_id":           schema.Int64Attribute{Required: true},
		"domain_id":         schema.Int64Attribute{Required: true},
		"id":                schema.Int64Attribute{Computed: true},
		"type":              schema.StringAttribute{Required: true},
		"domain":            schema.StringAttribute{Optional: true, Computed: true},
		"key":               schema.StringAttribute{Optional: true, Sensitive: true},
		"certificate":       schema.StringAttribute{Optional: true},
		"certificate_id":    schema.Int64Attribute{Optional: true},
		"country":           schema.StringAttribute{Optional: true},
		"state":             schema.StringAttribute{Optional: true},
		"city":              schema.StringAttribute{Optional: true},
		"organization_name": schema.StringAttribute{Optional: true},
		"department":        schema.StringAttribute{Optional: true},
		"request_status":    schema.StringAttribute{Computed: true},
		"status":            schema.StringAttribute{Computed: true},
		"active":            schema.BoolAttribute{Computed: true},
		"existing":          schema.BoolAttribute{Computed: true},
		"created_at":        schema.StringAttribute{Computed: true},
	}}
	return map[int64]resource.StateUpgrader{0: {PriorSchema: &v0, StateUpgrader: upgradeSSLCertificateV0}}
}

func upgradeSSLCertificateV0(ctx context.Context, req resource.UpgradeStateRequest, resp *resource.UpgradeStateResponse) {
	var old types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &old)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Copy the complete prior state first. This also preserves IDs and
	// observations on imported certificates whose creation type is absent.
	resp.State.RemoveResource(ctx)
	for name, value := range old.Attributes() {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(name), value)...)
	}
	// Leave the configured spelling (including type = "new") and all
	// flat inputs intact. Reformatting them during upgrade would create an
	// apparent key rotation in the user's first plan. Recover the old
	// empty domain sentinel as an absent value.
	if domain, ok := old.Attributes()["domain"].(types.String); ok && domain.ValueString() == "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("domain"), types.StringNull())...)
	}
}
