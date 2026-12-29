# Owns the site and its backends. Destroying this resource removes the site.
resource "laravelforge_load_balancer_site" "example" {
  organization    = "example"
  server_id       = 100
  domain          = "app.example.com"
  balancer_method = "round_robin"
  balancing       = [{ server_id = 101, port = 80, weight = 1 }, { server_id = 102, port = 80, weight = 1 }]
}
