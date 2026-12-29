variable "security_rule_password" {
  type      = string
  sensitive = true
  ephemeral = true
}

# List all users. Increment password_version when changing this password.
resource "laravelforge_security_rule" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  name         = "Preview"
  path         = "/preview"
  credentials  = [{ username = "reviewer", password = var.security_rule_password, password_version = 1 }]
}
