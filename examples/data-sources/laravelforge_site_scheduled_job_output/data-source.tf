data "laravelforge_site_scheduled_job_output" "example" {
  organization     = "example"
  server_id        = 100
  site_id          = 200
  scheduled_job_id = 400
}
