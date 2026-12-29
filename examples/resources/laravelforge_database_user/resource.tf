variable "database_user_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Include all intended grants when changing the password.
# An empty set requests removal of all assignments. Verify access directly in Forge.
resource "laravelforge_database_user" "example" {
  organization        = "example"
  server_id           = 100
  name                = "reports"
  database_ids        = [401]
  read_only           = true
  password_wo         = var.database_user_password
  password_wo_version = 1
}
