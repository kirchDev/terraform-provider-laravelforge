# Use this only when the site resource does not own push_to_deploy.
resource "laravelforge_site_push_to_deploy" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
}
