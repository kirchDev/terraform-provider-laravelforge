resource "laravelforge_scheduled_job" "example" {
  organization = "example"
  server_id    = 100
  name         = "Refresh reports"
  command      = "php /home/forge/app.example.com/current/artisan reports:refresh"
  frequency    = "hourly"
  user         = "forge"
}
