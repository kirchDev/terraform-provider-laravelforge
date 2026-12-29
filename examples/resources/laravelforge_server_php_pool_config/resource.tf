variable "server_php_pool_config_content" {
  type      = string
  sensitive = true
}

# Provide the complete replacement file. Protect state and any saved plans.
resource "laravelforge_server_php_pool_config" "example" {
  organization   = "example"
  server_id      = 100
  php_version_id = 400
  config         = var.server_php_pool_config_content
}
