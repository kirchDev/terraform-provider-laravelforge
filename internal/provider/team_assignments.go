package provider

import (
	"context"
	"errors"
	"fmt"
	"net/mail"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-laravelforge/internal/client"
)

type teamUserModel struct {
	ID     types.Int64 `tfsdk:"id"`
	RoleID types.Int64 `tfsdk:"role_id"`
}

type teamInviteModel struct {
	Email  types.String `tfsdk:"email"`
	RoleID types.Int64  `tfsdk:"role_id"`
}

var (
	teamUserType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"id": types.Int64Type, "role_id": types.Int64Type,
	}}
	teamInviteType = types.ObjectType{AttrTypes: map[string]attr.Type{
		"email": types.StringType, "role_id": types.Int64Type,
	}}
)

func (r *teamResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config teamResourceModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	validateOrgName(config.Name, 255, &resp.Diagnostics)
	_, diags := teamBody(ctx, config.Name, config.Users, config.Invites)
	resp.Diagnostics.Append(diags...)
}

func validTeamEmail(email string) bool {
	address, err := mail.ParseAddress(email)
	return err == nil && address.Address == email
}

// The team endpoints accept nested role objects. The individual invitation
// and membership endpoints use a flat role_id instead.
func teamBody(ctx context.Context, name types.String, users, invites types.Set) (map[string]any, diag.Diagnostics) {
	var diags diag.Diagnostics
	if configured(users) && len(invites.Elements()) > 0 {
		diags.AddAttributeError(path.Root("invites"), "Conflicting team membership settings", "Managing the complete users set would remove newly accepted invitees. Omit users when sending invitations and use laravelforge_org_team_member for individual memberships.")
	}
	body := map[string]any{"name": name.ValueString()}
	addRole := func(field string, entry map[string]any, role types.Int64) {
		if role.IsNull() || role.IsUnknown() {
			return
		}
		if role.ValueInt64() < 1 {
			diags.AddAttributeError(path.Root(field), "Invalid team role", "Each role_id must be a positive number.")
			return
		}
		entry["role"] = map[string]int64{"id": role.ValueInt64()}
	}
	if !users.IsNull() && !users.IsUnknown() {
		var values []teamUserModel
		diags.Append(users.ElementsAs(ctx, &values, false)...)
		entries := make([]map[string]any, 0, len(values))
		seen := make(map[int64]bool)
		for _, user := range values {
			if user.ID.IsUnknown() {
				continue
			}
			id := user.ID.ValueInt64()
			if id < 1 || seen[id] {
				diags.AddAttributeError(path.Root("users"), "Invalid team membership", "Provide a unique positive user ID for each team member.")
				continue
			}
			seen[id] = true
			entry := map[string]any{"id": id}
			addRole("users", entry, user.RoleID)
			entries = append(entries, entry)
		}
		body["users"] = entries
	}
	if !invites.IsNull() && !invites.IsUnknown() {
		var values []teamInviteModel
		diags.Append(invites.ElementsAs(ctx, &values, false)...)
		entries := make([]map[string]any, 0, len(values))
		seen := make(map[string]bool)
		for _, invite := range values {
			if invite.Email.IsUnknown() {
				continue
			}
			email := invite.Email.ValueString()
			key := strings.ToLower(email)
			if !validTeamEmail(email) || seen[key] {
				diags.AddAttributeError(path.Root("invites"), "Invalid team invitation", "Provide a unique email address for each invitation.")
				continue
			}
			seen[key] = true
			entry := map[string]any{"email": email}
			addRole("invites", entry, invite.RoleID)
			entries = append(entries, entry)
		}
		body["invites"] = entries
	}
	return body, diags
}

func teamUsersFromForge(ctx context.Context, members []client.RawResource, prior types.Set) (types.Set, error) {
	previous := make(map[int64]types.Int64)
	if !prior.IsNull() && !prior.IsUnknown() {
		var users []teamUserModel
		if diags := prior.ElementsAs(ctx, &users, false); diags.HasError() {
			return prior, fmt.Errorf("invalid team membership state: %s", diags.Errors()[0].Summary())
		}
		for _, user := range users {
			previous[user.ID.ValueInt64()] = user.RoleID
		}
	}

	users := make([]teamUserModel, 0, len(members))
	seen := map[int64]bool{}
	for _, member := range members {
		id, err := orgNumericID(member.ID)
		if err != nil {
			return prior, err
		}
		if seen[id] {
			return prior, fmt.Errorf("duplicate user ID in Forge team membership response")
		}
		seen[id] = true
		old, exists := previous[id]
		roleID, err := orgTeamRoleID(member, old)
		if err != nil {
			return prior, err
		}
		// An explicitly omitted role delegates the choice to Forge. Do not
		// change the identity of the set element if Forge applies a default.
		if exists && old.IsNull() {
			roleID = types.Int64Null()
		}
		users = append(users, teamUserModel{ID: types.Int64Value(id), RoleID: roleID})
	}
	result, diags := types.SetValueFrom(ctx, teamUserType, users)
	if diags.HasError() {
		return prior, fmt.Errorf("invalid Forge team members: %s", diags.Errors()[0].Summary())
	}
	return result, nil
}

var errTeamMembers = errors.New("reading members of the existing team")

// Require an explicit linkage (an ID or null) before using a membership
// snapshot for a full PUT. Missing or links-only data cannot prove that a
// member has no role.
func (r *teamResource) members(ctx context.Context, itemPath string, verify bool) ([]client.RawResource, error) {
	members, err := r.client.List(ctx, itemPath+"/members")
	if err != nil {
		// Keep the method and status for Create, and distinguish this
		// secondary read from a missing team during normal refresh.
		return nil, fmt.Errorf("%w: %w", errTeamMembers, err)
	}
	if verify {
		for _, member := range members {
			if len(member.Relationships["role"].Data) == 0 {
				// Neither member route documents an include option. Avoid
				// unbounded extra requests and never infer missing roles.
				return nil, fmt.Errorf("the Forge response did not confirm every team role. Check membership read access, refresh and retry. Use individual member resources for role changes")
			}
		}
	}
	return members, nil
}

// Preserve the actual role of each retained member when the plan
// delegates that choice to Forge. Never persist the temporary merged request
// as the user's configured set. Compare the effective roles to detect an
// already satisfied plan, even when the previous role was explicit.
func teamUpdateUsers(ctx context.Context, members []client.RawResource, planned types.Set) (types.Set, bool, error) {
	const retry = "refresh and review the current team before applying. No memberships have been written"
	actual, err := teamUsersFromForge(ctx, members, types.SetNull(teamUserType))
	if err != nil || !configured(planned) {
		return actual, false, err
	}
	var old, desired []teamUserModel
	if actual.ElementsAs(ctx, &old, false).HasError() || planned.ElementsAs(ctx, &desired, false).HasError() {
		return planned, false, fmt.Errorf("incomplete team memberships. %s", retry)
	}
	roles := make(map[int64]types.Int64, len(old))
	for _, entry := range old {
		roles[entry.ID.ValueInt64()] = entry.RoleID
	}
	for i, entry := range desired {
		if entry.ID.IsUnknown() || entry.RoleID.IsUnknown() {
			return planned, false, fmt.Errorf("incomplete planned memberships. %s", retry)
		}
		if role, ok := roles[entry.ID.ValueInt64()]; ok && entry.RoleID.IsNull() {
			desired[i].RoleID = role
		}
	}
	result, diags := types.SetValueFrom(ctx, teamUserType, desired)
	if diags.HasError() {
		return planned, false, fmt.Errorf("invalid team memberships. %s", retry)
	}
	return result, actual.Equal(result), nil
}
