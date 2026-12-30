# Legacy name. Prefer laravelforge_org_team_server_credential_share.
resource "laravelforge_org_server_credential" "example" {
  organization  = "example"
  team_id       = 7
  credential_id = 5
}
