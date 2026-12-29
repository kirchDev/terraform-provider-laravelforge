variable "server_ssh_key_public_key" {
  type = string
}

resource "laravelforge_server_ssh_key" "example" {
  organization = "example"
  server_id    = 100
  name         = "Deployment"
  user         = "forge"
  public_key   = var.server_ssh_key_public_key
}
