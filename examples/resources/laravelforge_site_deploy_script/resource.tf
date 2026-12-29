variable "site_deploy_script_content" {
  type      = string
  sensitive = true
}

# Provide the complete replacement file. Protect state and any saved plans.
resource "laravelforge_site_deploy_script" "example" {
  organization = "example"
  server_id    = 100
  site_id      = 200
  content      = var.site_deploy_script_content
}
