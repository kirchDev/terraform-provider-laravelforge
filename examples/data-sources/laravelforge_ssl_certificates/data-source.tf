data "laravelforge_ssl_certificates" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  domain_id    = 300
}
