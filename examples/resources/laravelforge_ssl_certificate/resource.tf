resource "laravelforge_ssl_certificate" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  domain_id    = 300
  type         = "letsencrypt"
  letsencrypt  = { verification_method = "http-01", key_type = "ecdsa" }
}
