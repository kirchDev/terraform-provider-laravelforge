# Allow the recipient to accept the invitation before managing the membership.
resource "laravelforge_org_team_invite" "example" {
  organization = "example"
  team_id      = 7
  email        = "developer@example.com"
  role_id      = 8
}
