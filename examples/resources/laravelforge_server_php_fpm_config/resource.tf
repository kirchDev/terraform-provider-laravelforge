variable "server_php_fpm_config_content" {
  type      = string
  sensitive = true
}

# Provide the complete replacement file. Protect state and any saved plans.
resource "laravelforge_server_php_fpm_config" "example" {
  organization  = "example"
  server_id     = 100
  php_version   = "php86"
  configuration = var.server_php_fpm_config_content
}
