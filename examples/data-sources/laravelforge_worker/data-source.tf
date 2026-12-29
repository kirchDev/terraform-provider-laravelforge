# Prefer laravelforge_server_background_process for new configurations.
data "laravelforge_worker" "example" {
  organization = "example"
  server_id    = 100
  id           = 400
}
