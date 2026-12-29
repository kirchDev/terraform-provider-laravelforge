variable "database_password_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Record the current server database password in Forge. Increment the revision on change.
resource "laravelforge_database_password" "example" {
  organization        = "example"
  server_id           = 100
  password_wo         = var.database_password_password
  password_wo_version = 1
}
