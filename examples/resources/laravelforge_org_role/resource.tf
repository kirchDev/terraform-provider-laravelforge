# List every permission this role should have. Keep Forge’s mandatory permissions.
resource "laravelforge_org_role" "example" {
  organization = "example"
  name         = "Site viewer"
  permissions  = ["server:view"]
}
