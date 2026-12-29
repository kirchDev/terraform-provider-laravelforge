resource "laravelforge_site_reverb" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  host         = "ws.example.com"
  port         = "8080"
  connections  = 1000
}
