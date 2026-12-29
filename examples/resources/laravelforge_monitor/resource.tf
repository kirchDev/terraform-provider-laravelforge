resource "laravelforge_monitor" "example" {
  organization = "example"
  server_id    = 100
  type         = "cpu_load"
  operator     = "gte"
  threshold    = 80
  minutes      = 5
  notify       = "ops@example.com"
}
