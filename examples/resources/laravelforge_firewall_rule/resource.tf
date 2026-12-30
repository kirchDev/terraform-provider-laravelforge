resource "laravelforge_firewall_rule" "example" {
  organization = "example"
  server_id    = 100
  name         = "HTTPS"
  type         = "allow"
  port         = "443"
  ip_address   = "192.0.2.10"
}
