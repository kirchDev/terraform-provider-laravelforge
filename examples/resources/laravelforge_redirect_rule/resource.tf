resource "laravelforge_redirect_rule" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  from         = "/old"
  to           = "/new"
  type         = "permanent"
}
