resource "laravelforge_site_heartbeat" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  name         = "Reports"
  frequency    = 5
  grace_period = 5
}
