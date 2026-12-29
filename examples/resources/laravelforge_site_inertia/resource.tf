# Forge currently exposes no endpoint to disable this integration.
resource "laravelforge_site_inertia" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
}
