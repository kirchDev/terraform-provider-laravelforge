# Legacy name. Prefer laravelforge_server_background_process.
resource "laravelforge_worker" "example" {
  organization = "example"
  server_id    = 100
  name         = "queue"
  command      = "php /home/forge/app.example.com/current/artisan queue:work"
  user         = "forge"
  processes    = 2
}
