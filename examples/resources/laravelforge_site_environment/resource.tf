variable "site_environment_content" {
  type      = string
  sensitive = true
  ephemeral = true
}

# Supply the complete environment file. Increment the revision when the file changes.
resource "laravelforge_site_environment" "example" {
  organization           = "example"
  server_id              = 100
  site_id                = 200
  environment_wo         = var.site_environment_content
  environment_wo_version = 1
}
