# Applying this resource puts the application into maintenance mode.
resource "laravelforge_site_laravel_maintenance" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  status_code  = 503
}
