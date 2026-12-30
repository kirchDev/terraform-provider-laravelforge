resource "laravelforge_site_healthcheck" "example" {
  organization         = "example"
  server_id            = 100
  site_id              = 200
  healthcheck_endpoint = "https://app.example.com/up"
  clear_on_destroy     = false
}
