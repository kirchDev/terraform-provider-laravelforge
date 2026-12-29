resource "laravelforge_server" "example" {
  organization              = "example"
  name                      = "app-1"
  cloud_provider            = "custom"
  type                      = "web"
  ubuntu_version            = "24.04"
  custom                    = { ip_address = "192.0.2.10", ssh_port = 22 }
  add_key_to_source_control = false
}
