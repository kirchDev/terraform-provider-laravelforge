# Read the current sensitive URL. Set rotation_version only to request rotation.
resource "laravelforge_site_deploy_hook" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
}
