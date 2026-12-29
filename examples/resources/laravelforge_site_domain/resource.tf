resource "laravelforge_site_domain" "example" {
  organization      = "example"
  server_id         = 100
  site_id           = 200
  name              = "api.example.com"
  www_redirect_type = "none"
}
