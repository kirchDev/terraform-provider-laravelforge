# Manage all backends for an existing load balancer site.
resource "laravelforge_site_load_balancing" "example" {
  organization    = "example"
  server_id       = 100
  site_id         = 200
  balancer_method = "round_robin"
  balancing       = [{ server_id = 101, port = 80, weight = 1 }, { server_id = 102, port = 80, weight = 1 }]
}
