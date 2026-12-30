data "laravelforge_org_team_invites" "example" {
  organization = "example"
  team_id      = 7
  include      = ["role", "team"]
}
