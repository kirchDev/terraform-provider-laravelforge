# Use an existing member ID. Invite a new member with laravelforge_org_team_invite.
resource "laravelforge_org_team_member" "example" {
  organization = "example"
  team_id      = 7
  id           = 400
  role_id      = 8
}
