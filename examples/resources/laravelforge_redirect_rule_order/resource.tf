# Include all redirect IDs in the desired evaluation order.
resource "laravelforge_redirect_rule_order" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  redirects    = [400, 401]
}
