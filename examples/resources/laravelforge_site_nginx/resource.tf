variable "site_nginx_content" {
  type      = string
  sensitive = true
}

# Provide the complete replacement file. Protect state and any saved plans.
resource "laravelforge_site_nginx" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  config       = var.site_nginx_content
}
