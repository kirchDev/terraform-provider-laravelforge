resource "laravelforge_site_scheduled_job" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  name         = "Refresh reports"
  command      = "php /home/forge/app.example.com/current/artisan reports:refresh"
  frequency    = "hourly"
  user         = "forge"
}
