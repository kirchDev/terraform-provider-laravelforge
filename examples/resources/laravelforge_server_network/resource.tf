# Supply every server that should remain in this network.
resource "laravelforge_server_network" "example" {
  organization = "example"
  server_id    = 100
  servers      = [101, 102]
}
