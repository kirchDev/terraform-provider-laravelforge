data "laravelforge_site_commands" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  sort         = ["-created_at"]
}
