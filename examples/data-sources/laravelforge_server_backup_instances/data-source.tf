data "laravelforge_server_backup_instances" "example" {
  organization            = "example"
  server_id               = 100
  backup_configuration_id = 400
}
