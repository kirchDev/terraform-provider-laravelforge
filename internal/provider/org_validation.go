package provider

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var (
	_ resource.ResourceWithValidateConfig = (*recipeResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgTeamMemberResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgTeamInviteResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgTeamRecipeShareResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgTeamServerShareResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgServerCredentialResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgRoleResource)(nil)
	_ resource.ResourceWithValidateConfig = (*orgServerCredentialVpcResource)(nil)
)

func validateOrgName(name types.String, limit int, d *diag.Diagnostics) {
	if configured(name) && (strings.TrimSpace(name.ValueString()) == "" || utf8.RuneCountInString(name.ValueString()) > limit) {
		d.AddAttributeError(path.Root("name"), "Invalid Forge name", fmt.Sprintf("Use a nonempty name of up to %d characters.", limit))
	}
}

func (r *recipeResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m recipeResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateOrgName(m.Name, 255, &resp.Diagnostics)
	enumDiagnostic(&resp.Diagnostics, "user", m.User, "forge", "root")
	if configured(m.TeamID) && m.TeamID.ValueInt64() < 1 {
		resp.Diagnostics.AddAttributeError(path.Root("team_id"), "Invalid recipe team", "The team ID must be positive.")
	}
}

func (r *orgServerCredentialVpcResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m orgServerCredentialVpcResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateOrgName(m.Name, 255, &resp.Diagnostics)
	if configured(m.Region) && !validOrgSegment(m.Region.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("region"), "Invalid provider region", "Provide the region identifier as one nonempty path segment.")
	}
	if configured(m.Credential) && m.Credential.ValueInt64() < 1 {
		resp.Diagnostics.AddAttributeError(path.Root("credential"), "Invalid VPC credential", "The server credential ID must be positive.")
	}
}

// CreateRoleRequest and UpdateRoleRequest both use the Forge Permission enum.
var orgRolePermissions = []string{
	"organization:view", "organization:manage", "organization:delete",
	"server:view", "server:create", "server:delete",
	"server:archive", "server:transfer", "server:manage-meta",
	"server:manage-packages", "server:manage-php", "server:manage-logs",
	"server:manage-network", "server:manage-nginx-templates", "server:manage-services",
	"server:manage-password", "server:create-keys", "server:delete-keys",
	"server:create-monitors", "server:delete-monitors", "server:create-databases",
	"server:delete-databases", "server:create-backups", "server:delete-backups",
	"server:create-daemons", "server:delete-daemons", "server:create-schedulers",
	"server:delete-schedulers", "server:web-terminal", "site:create",
	"site:delete", "site:meta", "site:manage-commands",
	"site:manage-deploys", "site:manage-nginx", "site:manage-project",
	"site:manage-environment", "site:manage-notifications", "site:manage-queues",
	"site:manage-redirects", "site:manage-security", "site:manage-ssl",
	"site:manage-integrations", "site:manage-heartbeats", "credential:view",
	"credential:manage", "team:view", "team:create",
	"team:delete", "recipe:view", "recipe:manage",
	"billing:manage", "storage:manage", "integrations:manage",
	"user:view", "resources:view", "resources:create-databases",
	"resources:delete-databases", "resources:manage-databases", "resources:create-buckets",
	"resources:delete-buckets", "resources:manage-buckets",
}

func (r *orgRoleResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var m orgRoleResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &m)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateOrgName(m.Name, 50, &resp.Diagnostics)
	if !configured(m.Permissions) {
		return
	}
	var names []types.String
	resp.Diagnostics.Append(m.Permissions.ElementsAs(ctx, &names, false)...)
	for _, name := range names {
		if !name.IsUnknown() && !slices.Contains(orgRolePermissions, name.ValueString()) {
			resp.Diagnostics.AddAttributeError(path.Root("permissions").AtSetValue(name), "Unknown Forge permission", "Use an assignable permission name such as server:view from the Forge permission catalog.")
		}
	}
}

func validateOrgReferences(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse, fields ...string) {
	for _, field := range fields {
		var id types.Int64
		resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root(field), &id)...)
		if configured(id) && id.ValueInt64() < 1 {
			resp.Diagnostics.AddAttributeError(path.Root(field), "Invalid Forge ID", "The "+field+" must be a positive integer.")
		}
	}
}

func (r *orgTeamMemberResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateOrgReferences(ctx, req, resp, "team_id", "id", "role_id")
}

func (r *orgTeamInviteResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateOrgReferences(ctx, req, resp, "team_id", "role_id")
	var email types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("email"), &email)...)
	if configured(email) && !validTeamEmail(email.ValueString()) {
		resp.Diagnostics.AddAttributeError(path.Root("email"), "Invalid invitation address", "Provide a single valid email address.")
	}
}

func (r *orgTeamRecipeShareResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateOrgReferences(ctx, req, resp, "team_id", "recipe_id")
}

func (r *orgTeamServerShareResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateOrgReferences(ctx, req, resp, "team_id", "server_id")
}

func (r *orgServerCredentialResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	validateOrgReferences(ctx, req, resp, "team_id", "credential_id")
}
